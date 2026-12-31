# 03 · Data flows (step-by-step, with observables)

The core flows a QA engineer must know cold. Each step lists **who acts**, **the
mechanism**, and **the observable** (what you check to prove the step happened).
Observables are the backbone of any test assertion.

---

## Flow A — End-to-end Evaluate

Trigger (`leap push --eval` or UI **Evaluate**) → node-server → engine main pod →
per-job Redis + engine-generics + streaming-handler → Elasticsearch + bucket →
dashlets → web-ui.

> Recall from [README.md](README.md): node-server publishes the job-creation
> request to RabbitMQ (`engine-job-creation`) and the **orchestrator** creates
> the k8s Job via the k8s API; "Evaluate" is `type:TRAINING / subType:Evaluate`;
> the **main engine pod** creates the runtime resources.

| # | Actor | Action | Observable (how QA verifies) |
|---|---|---|---|
| 1 | CLI / web-ui | POST `/evaluate/evaluate` `{versionId, projectId, batchSize, noVisualization}` through nginx :4589 | node-server access log `POST /evaluate/evaluate 200`; browser Network tab returns a Job with status `UNSTARTED` |
| 2 | node-server (evaluate logic) | Guards (`assertWithinConcurrentEvaluateLimit`, `assertNoActiveEvaluateJob`); allocates `inference_artifact_id`, `vis_artifact_id`, `es_model_id` on the version; writes `evaluateParams` | `db.versions.findOne({_id})` shows `resources.*` populated + `evaluateParams`. Over limit → HTTP **429** `CONCURRENT_EVALUATE_LIMIT` |
| 3 | node-server | Inserts job `{type:'TRAINING', subType:'Evaluate', status:'UNSTARTED', trigger:'Manual'}`; builds `EvaluateRequest` | `db.jobs` has the new doc; job id returned to client |
| 4 | node-server (`engine.ts`) | Uploads request JSON to bucket; reads `engine-job-template-cm`; resolves machine type + auto-settings; uploads `k8s_engine_generic_settings.json` + `k8s_engine_redis_settings.json`; **publishes a create request to RabbitMQ queue `engine-job-creation`** (9-min TTL); the **orchestrator** admits it against a cluster-memory ledger and **creates the k8s Job**; job stays `UNSTARTED` until the orchestrator's `active_jobs_report` promotes it to `PENDING` | `kubectl -n tensorleap get jobs` shows **`evaluate-<jobId>`** with labels `jobId=<jobId>`, `projectId=<projectId>`, `hasWorker=true`; bucket has the payload JSON + `pods-settings/<versionId>/…`; node-server log `Engine job creation request published`; UI gets a PENDING notification |
| 5 | k8s + main engine pod | Schedules the pod; optional **pippin** init container builds a custom generic image; entrypoint pulls payload, registers RabbitMQ feedback, publishes `STARTED`, dispatches to `Manager.run` | `kubectl get pods -l jobId=<jobId>` Running; pod log `starting engine worker...` → `manager is running`; job `PENDING→INITIALIZING→STARTED` |
| 6 | main engine pod (`Manager.run`) | Creates **per-job Redis** Pod+Service (waits for PING), then the **streaming-handler** Deployment (replicas=1) and the **generic-process** Deployment | `kubectl -n tensorleap get pod,svc,deploy -l jobId=<jobId>` → `redis-<jobId>` Pod+Svc, `deploy/streaming-handler-<jobId>`, `deploy/generic-process-<jobId>`; pod log `Per-job Redis ready`; `redis-cli -h redis-<jobId> PING → PONG` |
| 7 | main engine pod (LeapTrainer) | Publishes version resources (`es_metrics_index`, `es_inspection_index`) to node-server; loads weights; writes inspection report to ES; enqueues sample ids to the dataset `to_generate` queue; starts streaming scaler | `db.versions` now has `resources.es_metrics_index/es_inspection_index`; `GET <ES>/_cat/indices` shows the metrics + inspection indices; `redis-cli LLEN dataset_<state>_to_generate_<jobId> > 0` |
| 8 | engine-generics | Runs customer `preprocess`+`get_sample` → inputs + ground-truth; pushes ready samples to `dataset_<state>_<jobId>_ready`; self-sizes memory. For element-instance projects, push-time sizing (`engine/src_tensorleap/utils/memory_estimation.py`, called from `importmodel.py`/`validate_assets.py`) folds in GT instance rows and a probed false-positives-per-parent estimate, and `LeapTrainer._ratchet_evaluate_memory_for_instances` (`trainer/leaptrainer.py`) raises the evaluate pod's memory floor upward (never down) once the real instance/FP row counts are known mid-run | `kubectl logs deploy/generic-process-<jobId>` `samples generator: generate single sample`; `LLEN dataset_<state>_<jobId>_ready` rises; customer error → `Sample generator failed` + a UI warning; bucket `pods-settings/<versionId>/k8s_pods_settings.json` `evaluate` memory can increase across a run for instance projects (log `Raising evaluate pod settings for instance rows`) |
| 9 | main engine pod (`evaluate_epoch`) | Pops ready samples, runs **inference**, computes metrics inline (default), pushes batches round-robin across **sharded** keys `streaming_evaluate_<jobId>_s<N>_queue` (default 8 shards, `STREAMING_QUEUE_SHARDS`; or `metrics_<jobId>` in dedicated mode) | pod log `Pushing  elements to redis key: streaming_evaluate_<jobId>_s<N>_queue`; `LLEN` on the shard keys > 0; backpressure = push loop blocks when a shard's len > per-shard threshold |
| 10 | streaming-handler | Pulls bulks (≤1000 — `STREAMING_BULK_SIZE` — or 20s), uploads latent space to bucket (evaluate queues only), indexes metrics+metadata to ES (`es_metrics_index`) | `kubectl logs deploy/streaming-handler-<jobId>` `indexing docs to elasticsearch`; `GET <es_metrics_index>/_count` rises; bucket latent-space objects appear under `inference_artifact_id` |
| 11 | main engine pod (scaler thread) | Scales streaming-handler replicas from push/pull counters | `kubectl get deploy streaming-handler-<jobId>` replica count changes; scaler log lines |
| 12 | main engine pod (completion) | Waits for metrics + streaming queue drain; runs `post_processing_evaluate` (visualizers/insights unless `noVisualization`); publishes `FINISHED` + final resources; Job completes; runtime resources torn down | `kubectl get job evaluate-<jobId>` `succeeded=1`; per-job pods/deploys/svc disappear; job `FINISHED`; UI flips version to evaluated |
| 13 | node-server (RabbitMQ subscriber) | Throughout: consumes feedback (`update_job_status`, `update_session_action`, `failure_jobs_report`, `active_jobs_report`, version resources); updates Mongo; forwards to browser via socket.io | node-server log handler activity; Mongo job/version update in real time; WS `serverMessage` frames in DevTools |
| 14 | orchestrator | Independently polls k8s for failed/active pods; reports so a pod that died silently is still marked FAILED | `engine-orchestrator` logs; job flips `FAILED` even after an OOMKill that never reported |
| 15 | web-ui + node-server (dashlets) | On opening dashboards, UI requests dashlet data; node-server runs ES aggregations vs `es_metrics_index` + reads bucket payloads; UI renders | Network tab: dashlet/model-metrics requests return data; UI renders populated charts. **Empty dashlet ⇒ `es_metrics_index` missing/empty ⇒ eval didn't finish** |

### Evaluate failure modes (full catalog in [07-failure-modes.md](07-failure-modes.md))
- Customer code error in `get_sample` → `Sample generator failed`; if >20% samples
  discarded → `Evaluation failed due to too many discarded samples` (job FAILED).
- `DatasetScriptException` → UI `Dataset code had crashed`, job FAILED.
- OOMKill (under-provisioned auto-settings) → pod `OOMKilled`/exit 137/`Evicted`;
  orchestrator maps these to `OOM_KILLED` — **except** exit 137 on a pod being torn
  down (`deletion_timestamp` set), which is treated as teardown (`UNKNOWN`), not OOM.
  Element-instance projects are the main risk here: push-time sizing only sees GT
  instance rows and a single probed parent's false positives, so a run whose real
  false-positive rate or instance LS width is much larger than the probe can still
  OOM before the mid-run ratchet (`_ratchet_evaluate_memory_for_instances`) catches up
  — it raises the floor for the *next* run, not the one currently OOMing.
- ImagePull on engine/generic/redis → pod `ImagePullBackOff`; redis-specific fast-fail.
- Redis backpressure → `LLEN` on the `streaming_evaluate_<jobId>_s<N>_queue` shards stays high; `noeviction`
  means a too-small redis OOMs rather than evicts.
- ES NaN/indexing drops → `failed to index docs to elasticsearch`; `_count` < evaluated samples.
- ES 503 low disk → `low available disk space (<150GB)`.
- Feedback lost → reconciled to FAILED by orchestrator active/failed-jobs polling.
- Concurrency guard → `An evaluate job is already running` / HTTP 429.

### Foundation embeddings (`-u foundation`, new)
An optional extra pass alongside Evaluate/Continue-Evaluate: two extra ONNX
Runtime GPU encoders (SigLIP2 for images, OWLv2 for element-instance crops)
compute extra latent-space columns per sample without re-running the user's
model (`engine/src_tensorleap/foundation/**`; full write-up in the engine
repo's `docs/foundation-encoders.md`, not duplicated here). Triggered via
`leap push -u foundation`, optionally combined with `-u samples` (one
continue-evaluate job) — see [08-test-playbooks.md](08-test-playbooks.md) and
[02-components.md](02-components.md) for the full `-u` semantics.
`foundation` alone (no new samples) routes through `UpdateEvaluateArtifact`
(`node-server/src/evaluate/logic.ts`), i.e. the same `Update Evaluate`
subtype/`update-evaluate-<jobId>` job as other in-place update actions — it
does **not** mint a new job type. New job event `Foundation embeddings`. GPU
budget is checked at job start (new structural failure mode, not an OOMKill —
see [07-failure-modes.md](07-failure-modes.md)); per-row encode failures are
reported as skips on the Evaluate status row, not a job failure.

---

## Flow B — Auth + UI render (dashboard/dashlet)

Browser → nginx :4589 → Keycloak → web-ui → node-server REST/socket.io →
Mongo/ES/bucket → rendered dashlet.

| # | Actor | Action | Observable |
|---|---|---|---|
| 1 | Browser | Open `http://localhost:4589`; k3d maps host 4589 → ingress-nginx :80 (4589 is the installer default, **not** in any ingress manifest) | first `GET /` → `index.html` 200 |
| 2 | ingress-nginx | Path routing: `/api`,`/socket.io` → node-server; `/auth/realms`,`/auth/resources` → keycloak; else → web-ui | all of UI/API/auth share one origin (no cross-origin) |
| 3 | web-ui | `getAuthProvider()` → Local vs Keycloak; shows `AuthLoadingScreen` (`role=status`, `aria-label='Loading authentication'`) until known | POST `…/getAuthProvider` 200; DOM element `role=status` present during load |
| 4 | web-ui Keycloak adapter | `keycloak.init({onLoad:'check-sso'})`; if unauthenticated → `getAuthStatus()`: `NoUsers` → `register()`, else `login()` (redirect) | `GET /auth/realms/tensorleap/...` 200; redirect to Keycloak login; cookies `KEYCLOAK_SESSION`/`KC_RESTART` on `/auth` |
| 5 | Keycloak | Credentials → auth code → PKCE token exchange | `POST …/openid-connect/token` 200 `{access_token, refresh_token, id_token}`; URL cleaned of code/state; app shell renders |
| 6 | web-ui api-client | Silent `refreshToken()`, then header **`Authorization: KBearer <token>`** (custom scheme), `credentials:'include'`, basePath `<origin>/api/v2` | DevTools: any `/api/v2` request → `Authorization: KBearer eyJ…`; a `uniqueId` cookie is sent |
| 7 | node-server auth | `expressAuthentication` → `getAuthUser`: `isUserRequest` requires `KBearer` prefix; decode email → `usersDb.findByEmail`; `validateConcurrentUsers` vs cookie `uniqueId` → 409 on mismatch; scope checks | 401 `No token provided` (missing/wrong scheme); 401 `User not found`; 409 `Conflict user connections`; 403 demo/license |
| 8 | web-ui socket.io | `io(WS_URL,{path:'/socket.io', withCredentials:true, auth:(cb)=>...})`; the `auth` callback calls `getFreshToken()` (refreshes if near-expiry) and sends `{Authorization:'KBearer <token>'}` on **every** connect/reconnect, so a reconnect after expiry carries a live token; listens `serverMessage`,`authenticated`,`connect_error` | DevTools → WS: `/socket.io` upgrade 101; **auth is in the handshake `auth` payload, not a header**; server emits `authenticated` |
| 9 | node-server socket server | Reads `handshake.auth.Authorization` → find user → `socket.join(userId)` → emit `authenticated`; `sendMessage(userId,msg)` emits `serverMessage` | node-server log `WS client connected` → `WS Sending message to user`; bad token → `authentication_error` |
| 10 | web-ui dashboard | Dashlet resolves shared fields via `getDashletFields` (ES mappings); branches into empty/error/data states | POST `…/dashboards/getDashletFields` 200; the DOM **text** is the QA signal (see taxonomy below) |
| 11 | web-ui Analytics dashlet | Renders the chart, or (no version selected) `Select a version to see data.` — the dashlet container no longer has a stable `id` (the Guiding Tour feature and its `TOUR_SELECTORS_ENUM` ids were removed, not replaced; see 06-ui-inspection.md) | Locate by topbar label/position, not a DOM id; empty-version text distinguishes "no version" from "no data" |
| 12 | web-ui XYViz/HeatmapViz → node-server | `getXYChart`/`getHeatmapChart({projectId, versions, filters(mapToEsFilters), xField, yField/colorField, aggregation})`. The Y/color field can be the pseudo-field `_count` (**Sample Count**, or **Element Count** when `elementInstance` is set) — the UI sends `aggregation:Count` and relabels the response key client-side (`renameDataField`, `web-ui/src/dashboard/dashlet/Analytics/ElasticVis/utils.ts`) since node-server answers it with each bucket's own `doc_count`, no metadata field involved. **`elementInstance` can now default from the project** (EN-2560): `resolveElementInstance(stored, project) = stored ?? projectDefaultElementInstance(project)` (`web-ui/src/dashboard/dashlet/PopulationExploration/latentSpacePopulation.ts`) — a project with element instances defaults dashlets/actions to Element Count with no user toggle interacted with; stored `false` (explicit) still wins over the default | POST `…/sessionmetrics/getXYChart`/`getHeatmapChart` 200 `{charts:[…]}`; `charts:[]` = empty-ES case; a `_count` request still returns a per-bucket value even when no numeric/string field is selected |
| 13 | node-server → Elasticsearch | Builds aggregation query vs the team/version index; runs `_search`. The `_count` pseudo-field skips building any aggregation block and is read back from each bucket's `doc_count` (`node-server/src/utils/elastic/QueryBuildingBlocks/genericDataCharts/{builder,resonseParser}.ts`); `elementInstance` filtering now matches on `metadata.builtin_instance_metadata_is_instance` directly (the `.keyword` subfield was dropped as a bug fix — `node-server/src/modelmetrics/logic.ts` `buildInstanceModeFilter`) | `GET /<index>/_search` returns buckets; confirm index: `GET /_cat/indices?v | grep <teamId>`; node-server log `Index exists: <bool>`; a bucket for a `_count` field has no corresponding `agg_<field>` key, only `doc_count` |
| 14 | web-ui MultiCharts (render proof) | `isLoading` → spinner; `!charts.length||error` → `NoDataChart` ("No results found"); per-cell no-data → `No data` span; else draws cells | **Assert negatively** (no "No results found", no "No data" span, no spinner) **and positively** (chart SVG/canvas inside the Analytics dashlet container, axis labels, plotted series — locate the container by topbar label, no stable `id` any more) |
| 15 | node-server storage (bucket) | For sample/population payloads, returns MinIO **presigned GET** URLs (host rewritten to same origin) or streams the object; UI GETs the blob | DevTools: request to a presigned URL (`X-Amz-Signature`/`Expires`) 200; the Population Exploration dashlet shows a "processing…" placeholder while preparing, replaced by the scatter map when rendered (no stable `id` on either state any more) |
| 16 | engine → RabbitMQ → node-server → socket.io → UI | Job status flows back; node-server emits `serverMessage`; UI refetches | node-server log `WS Sending message to user`; rabbitmq mgmt UI shows queue activity; after an Evaluate completes, a previously "No results found" dashlet repopulates **without page reload** |

### Auth/UI failure modes (full catalog in [07-failure-modes.md](07-failure-modes.md))
- **Auth redirect loop**: check-sso fails (clock skew / wrong realm URL / blocked
  cookies; on non-localhost plain HTTP the Web-Crypto polyfill must be active or
  PKCE S256 fails) → `AuthLoadingScreen` never clears.
- **Wrong auth scheme → 401**: harness sending `Bearer` instead of `KBearer`.
- **User not in Mongo → 401** `User not found` despite a valid token.
- **Concurrent-user 409 loop** → forced to `/conflict-users`.
- **CORS / nginx misroute**: `/socket.io` returning the web-ui `index.html` (HTML)
  instead of an engine.io handshake means the `/socket.io` path rule isn't matching.
- **Socket disconnect / auth fail**: WS `authentication_error`; live updates stop.
- **Empty dashlet** — distinguish the causes (next).

### Error bars on Bar/Line Analytics dashlets (EN-2591, new)
For a Bar or Line chart with an **Average** aggregation (not `_count`), the
dashlet settings show an **Error bars** selector under the Y axis: Standard
deviation / Standard error (SEM) / 95% confidence interval / Min-max
(`supportsErrorBars`, `web-ui/src/dashboard/dashlet/Analytics/form/errorBars.ts`).
No extra request — node-server already returns `std`/`count`/`min`/`max` for
the point's y-field in the same `getXYChart`/`getHeatmapChart` row's
`metadata` object (`extended_stats` aggregation; `parseSpreadStats`,
`node-server/src/utils/elastic/QueryBuildingBlocks/genericDataCharts/resonseParser.ts`).
Bar charts draw a whisker per point; line charts shade a band around the
line instead (crowds less with many x buckets) that closes onto the line at
a point with no spread (single sample, or an empty bucket).

### Compare top panel (model-version comparison, new)
Opened from the dashboard top panel: pick a **reference** and **candidate**
version; web-ui's `CompareTopPanel.tsx` calls node-server's compare-stats
endpoint, backed by `node-server/src/modelmetrics/compareQuery.ts`
(`buildCompareQuery`/`parseCompareAggregations`), then renders an overall
verdict chip plus a **Failure modes · by verb** section
(`web-ui/src/dashboard/top-panel/compareVersions.ts`). Distinct from the
Analytics dashlet's field compare (Flow B #12-14) — this reads matched
failure modes (from Insights) and overall/per-split/per-population stats for
the two versions side by side.
- **Verbs are now `improved | regressed | new | held`** (`VERBS`,
  `compareVersions.ts`) — the old `fixed` and `few` verbs are gone; a
  reference-only failure mode that the candidate didn't regress is `improved`
  (no more "fixed" distinction), and "too few samples to call" folds into
  `held` (`change.tooFew` is still tracked and surfaced in text, just not as
  its own verb/chip).
- **A failure mode can now be read on more than one metric**
  (`ownMetrics`/`failureModeFields`, plural — replacing the old singular
  `ownMetric`/`failureModeField`). The first metric decides the card's verb;
  the rest show as a `+N` badge (or `MIXED` in amber if any of them moved the
  opposite way) on the failure-mode card, expanded in the detail view.
- **Verdict is now gap-closed, not just direction**: `gapToRest` computes how
  far behind the rest of the data the reference was on a failure mode's
  metric; `readFailureModes` scores the candidate by the share of that gap it
  closed (`MIN_GAP_SHARE = 0.2` placeholder, not yet calibrated) with a 95%
  margin, and sorts `improved` entries by how much of the gap they closed.
  The detail view shows a **Gap closed N% ± M%** chip when computable.
- **Failure modes on a filter run count too, not just whole-dataset ones**
  (`isTopFailureMode`, was `isGlobalFailureMode`) — any top-level insight (not
  a sub-cluster) is read, whichever it was found on. For a filter-run one,
  `scopeOf` (`compareVersions.ts`) resolves the filter (the largest reference
  insight's `es_filters_used_in_analysis`), and `gapToRest`'s "rest of the
  data" baseline becomes the rest of that filtered subset instead of the
  whole dataset; the card's tooltip shows "found on the filter …" in that
  case.
- **Global KPIs (new field type)**: a metric function can now return
  `List[List[GlobalKpiElement]]` (`label`, `numerator`, `denominator` —
  `code_loader/contract/datasetclasses.py`), a ratio-of-sums KPI (e.g.
  recall, IoU) distinct from the older scalar `metrics.kpi_*` convention.
  Engine's `MetricsAggregation._convert_confusion_matrix_elements`
  (`engine/src_tensorleap/trainer/metrics/metricsaggregation.py`) extracts
  these alongside confusion-matrix elements; `Reporter.batch_report`
  (`engine/src_tensorleap/reporter/reporter.py`) writes them to each sample
  doc's new `global_kpis` field, tagged with a `bucket` (CRC32 of the sample
  id mod 32) used later for a leave-one-bucket-out margin. node-server's
  `compareQuery.ts` aggregates `global_kpis` as a **nested** ES aggregation,
  summed by name/bucket/label (`globalKpiAggs`/`toGlobalKpis`/`sumGlobalKpis`),
  and returns `VersionStats.globalKpis`. web-ui's `withGlobalKpis` folds these
  into the regular per-field stats (`globalKpiStats`/`globalKpiPairs`) so they
  read like any other compare field, exposed both **pooled** (one ratio over
  all labels) and **macro** (mean of per-label ratios, **over only the labels
  the other version also measured** — a class one side never predicts is
  excluded from both means, `macro(kpi, other)` in `compareVersions.ts` —
  field suffix `.macro`) via `globalKpiFields`; `bucketMargin` gives the
  macro/pooled field's significance margin from the per-bucket sums. A
  project whose KPI has over 1,000 labels gets no per-label breakdown from
  node-server (ES bucket cap), so its macro field silently falls back to the
  pooled ratio.
- **Overall verdict is by majority, not any-regression-wins** (`overallVerdict`,
  `compareVersions.ts`): counts overall metrics that moved better vs. worse
  and the chip/section follow whichever side has more; a tie is `held`. When
  some metrics moved each way the verdict still picks the majority side but
  adds a `MIXED` badge (amber) next to it, so one metric moving down no
  longer alone flips a mostly-better candidate to `regressed`.
- **Bar scaling**: split bars (`SplitBars`) now scale via `barHeight`
  (`compareVersions.ts`) — an axis starting near the lowest value (10%
  padding via `addOffsetToDomain`) instead of at 0, so small inter-version
  differences are visible instead of flattened against a tall bar.
- **Tests are read alongside failure modes** (`readTests`/`ReadTest`,
  `testPopulationId` = `test:<cid>`, `compareVersions.ts`): each project test
  (`SessionTest`) becomes its own compare population (its `datasetFilter`) on
  its own metric (`testFilter.field`) and shows as a **TEST** card among the
  verb groups. Verb is by the test's pass condition (`testPasses`, mirrors
  node-server `hasTestSucceeded`; threshold passes): `improved` = failed on the
  reference, passes on the candidate; `regressed` = the reverse; else `held`
  (also `held` below `MIN_SHARE` of shared samples). A test made from a failure
  mode (`testCovers`) replaces that failure mode's card. Tests that can't be
  read show "N tests could not be read on these versions".
- **Two requests, numbers first** (`useCompareStats`,
  `web-ui/src/core/data-fetching/compare-stats.ts`): `getCompareStats`
  (each version's own numbers) and `getPairedCompareStats` (per-sample
  differences, much slower) are fetched separately, each aborting its
  in-flight predecessor. The Overall table shows as soon as stats arrive;
  until `paired` lands the verdict chip reads **Reading…** (`PendingChip`),
  failure modes/tests show as `UnreadCard`s with a `PendingNote`, and a
  paired failure shows **Not read** + "Try again" (`pairedError`, `retry`)
  without blanking the numbers. Node-server side: `getPairedCompareStats`
  (`modelmetrics/compare.ts`) splits samples into partitions
  (`partitionCount(sizes, numFields)` — fewer samples per query beyond 5
  fields, floor `MIN_SAMPLES_PER_QUERY` 5000), runs 2 per comparison
  (`PAIRED_CONCURRENCY`) under a shared 4-slot limiter (`createSlots`), and
  skips unstarted partitions (`UserError` 499 "cancelled") once the client
  socket is destroyed. Its queries are sent with `maxRetries: 0` (no resend on
  a connection error or 502/503/504), and the partition queries drop the
  per-sample buckets from the ES response (`PAIRED_FILTER_PATH`,
  `comparePairedQuery.ts`).
- **`?compare=<reference>..<candidate>` links** (`COMPARE_VIEW_KEY`,
  `web-ui/src/url/url-builder.ts`): `CompareFromLink`
  (`src/dashboard/top-panel/`) drops the parameter and opens this compare panel
  for the pair; a deleted version gives a "no longer exists" warning. The compare
  view dialog, its **Summary** action, **Download HTML** and
  `POST /insights/getInsightSamples` no longer exist. Panel data logic lives in
  `useCompareData` / `compareVersions.ts`.
- **Overall section is a one-line-per-metric table**: METRIC / REF / CAND /
  CHANGE columns (REF/CAND hide when the section is narrow), `ChangeCell`
  shows `▲/▼ delta ±margin` (rates in `pts`) or "within noise"/"too few"; a
  single `SourceBadge` (`N CUSTOM` / `BUILT-IN`) replaces per-row badges.
- **Passing tests are folded**: tests that pass on both versions
  (`stillPasses`) are hidden under Held behind an "N tests still pass · show"
  toggle; a test failing on both (`stillFails`) is held but drawn red.
- **Select in a failure-mode card** replaces the scatter selection in **both**
  versions with that failure mode's samples, matched by sample identity
  (`FailureModeDetail`, web-ui #3690); the sample grid lists first the samples
  most versions drew.
- **Opening a card no longer touches the dashboard**: the open failure
  mode/test is panel-local state (`opened`), not the dashboard's insight
  filter (`displayInsight`/`handleGlobalFiltersChange` are no longer used
  here), so it doesn't survive as a dashboard filter.
- **Actions column** (right of the failure-modes section, icon-only when the
  panel is narrow): `Color by outcome` and `Change versions` (previously icon
  buttons in the header). Color by outcome paints **both** versions' scatters
  by sample id (`applyScatterOverlay`, `ScatterMetadataOverlay`)
  and adds a 4th outcome `new data` (`Outcome`; in the candidate's training set
  but not the reference's, via `fetchAllFilteredSampleIds` on `dataset_state`).
  If the training lists can't be fetched, a warning snackbar says no sample is
  marked new data. Compare button on the dashboard bar shows only with 2+
  models on the dashboard (web-ui #3656).

### Stored version comparison (analysis report progress)

Separate from the panel above: node-server computes it **in its own process** (no
engine job or pod) and stores one record per model in Mongo `versioncomparisons`
(`node-server/src/comparisons/`; `_id` = the model's `experimentId`).

- **"Previous version"** (`previousModel`, `modelOrder.ts`): the same person's
  nearest earlier model that has an analysis report and a complete evaluation,
  else anyone's. A model without a report is passed over (one that starts a
  group still ends the history), so the second version of a project reads
  `first` if the first one never got a report.
- **Started by:** publishing an analysis report (`recordComparison`, not
  awaited), `tl_compare_versions`, or `POST /comparisons/getVersionComparison`.
  `demo` users never start a run.
- **States:** `ready | computing | failed | first | superseded | none`. A ready
  step goes out of date when either version's evaluation, insights revision,
  failure modes or failure-mode settings change, or `RULES_VERSION` is bumped
  (4 since node-server #2010). Runs queue one at a time,
  heartbeat every 30s and fail after 15 min (`RUN_LIMITS`, `logic.ts`).
- **Answer fields from node-server 11.0.207** (`groupView.ts`, `logic.ts`):
  each group entry has `history` (one point per version that measured it:
  `state`, `flagged`, `gap` to the rest of the data, `closed`, `samples`,
  `fix`) and `tests` (ids of project tests whose single `cluster` filter names
  only that failure mode's cluster files); the answer has `newest` and
  `newerReport`. Steps computed earlier have no `gap`.
  `tl_compare_versions` reports the test count as `regressionTests`.
- **State meanings** (`groupView.ts`): `new` = first found in this version,
  even if the samples did as badly before (caveat `firstFlaggedNotWorse`).
  `cameBack` only after `fixed`; a failure mode that stopped being flagged
  without being fixed stays open and is not "came back" when flagged again.
- **Overall metrics:** with KPIs, the built-in loss is stored too, for display;
  the KPIs alone decide the verdict.
- **UI:** `NativeReport` → `useReportProgress`
  (`web-ui/src/analysis-reports/reportProgress.ts`) calls
  `api.getVersionComparison`. A 404 (server without the route) shows the report
  without progress. `ReportView.tsx` shows the report's tiles and **Summary**
  first, then a **Progress** block: a headline ("N of M failure modes fixed"),
  state tiles (click filters the list) and **Version history** (a graph per
  overall metric, a version table and one block per failure mode). The
  **Failure modes** list follows, with filter tabs (All and one per state),
  search and sort (an entry with no description of its own links to the
  earlier report that has one; extra findings sit under **More failure
  modes**): Open, then Fixed, which includes earlier fixes (folded),
  and Set aside. Rows open in place. The state key `unchanged` reads **Held**
  (also in `tl_compare_versions`).
- **Fields from api-client 11.0.207** (web-ui pins it since #3693): the
  per-version blocks, gap and **Regression test** columns, row stories and the
  earlier-report bar (`EarlierBar`, which links to the newest report and removes
  test adding and decisions there).
- **Adding tests from the report** (`useReportTests.tsx`): **Add
  test** / **Add the missing N** confirms first (`AddTestsDialog`), skips tests
  with the same rule on the same sample files (`sameTest`), and calls
  `createSessionTest`; names read `<test> — Failure Mode #<n> (<version>)`.
- Opening a report sends the Mixpanel event `analysis_report_opened`
  (`source` = `reports_tab | another_report | new_report_banner |
  direct_link`); reloading the page on the open report sends none
  (`reportOpened.ts`).
- **New-report banner** (`NewReportBanner.tsx`, above the dashboard): "New
  analysis report" + **open report** for the newest report of the current project
  that the user has neither opened nor dismissed, with "N more in the Reports
  tab". Hidden while a report is open. Dismiss covers every unopened report
  (UI-state keys `openedAnalysisReports`, `dismissedAnalysisReportBanners`).

---

## Dashlet empty-state taxonomy (do not conflate these)

| DOM text | Stage | Meaning | Is it a bug? |
|---|---|---|---|
| `Loading...` | dashletFields | still fetching config | transient |
| `Sorry, there was an error fetching the visualization's config` | dashletFields | `getDashletFields` failed (ES mapping endpoint / ES down) | **yes** — investigate ES |
| `Training/Evaluation process is required to visualize data` | dashletFields | no aggregatable/numeric fields in the mapping | no — pre-data state |
| `Select a version to see data.` | Analytics dashlet | no model version selected | no — user input state |
| `No results found` (NoDataChart) | MultiCharts | `getXYChart` returned `charts:[]` (index missing / no metrics / filters exclude all) | depends — see [07](07-failure-modes.md) |
| `No data` (per cell) | MultiCharts cell | that cell's aggregation is empty | depends |

A **rendered** dashlet = none of the above texts present **and** chart geometry
(SVG/canvas, axis labels, series) inside the dashlet's `id` container.

---

## Flow C — Collection sample-viewer grid

What happens when you open a collection (Collections drawer → a collection's
**view**/grid icon) and scroll its sample grid with a visualizer selected. This is a
**different** path from a dashlet (Flow B): samples are ordered by a per-collection
Elasticsearch index and visualized on demand by a `STREAMING_SAMPLES_VIS` job (see
[09](09-job-catalog.md#streaming-samples-vis-streaming_samples_vis)), with an
in-memory client-side cache.

> **Key distinction: rendering a cell ≠ requesting its visualization.** The grid
> renders the visible cells *immediately* as you scroll; only the visualization
> *fetch* is deferred until scrolling settles. A cell with no cached image renders a
> spinner (`CellLoader`), not a blank or a `No data`.

| # | Actor | Action | Observable (how QA verifies) |
|---|---|---|---|
| 1 | web-ui | Open the collection view (grid icon); pick a **model** (version) + a **visualizer** (e.g. `default_image_visualizer`) | URL has `panel=collections`; header `COLLECTION: <name> (<N> samples)` |
| 2 | web-ui → node-server | `ensureCollectionIndex({projectId, collectionId, inferenceArtifactId})` tags the samples' docs in the version's metric index with `collectionId` (lock and result kept per metric index in `reindexStates`); while `status:'building'` it **polls every ~2s**, reporting `esIndexedCount/samplesCount` | POST `…/sample-collection/ensureCollectionIndex` 200; header badge **`Indexing… X / Y`** while building; `GET <es_metrics_index>/_count` with a `term` on `collectionId` matches the collection; an edit that keeps the size is re-indexed too (node-server #2014) |
| 3 | web-ui → node-server | `getCollectionSampleOrder` returns **cursor-paginated** sample identities (client fetches `TABLE_PAGE_SIZE=500` rows per page, capped server-side by `MAX_PAGE_SIZE=10_000`) with server-side **sort/filter**; `loadMore` rides `search_after` cursors | POST `…/sample-collection/getCollectionSampleOrder` 200 `{rows/samples, total, cursor}`; `total` drives the scrollbar |
| 4 | web-ui (`VirtualizationGrid`) | Renders only the visible window **+ overscan**, re-rendering on **every scroll tick** (no debounce). Each `SampleCell` reads the vis cache reactively (`useVisStoreEntry` → `useSyncExternalStore`); a miss shows `CellLoader` | DOM: cells mount/unmount live while scrolling; uncached cells show a spinner, not a blank |
| 5 | web-ui (debounced request) | ~300 ms **after scrolling stops**, two stacked trailing-only debounces (`VIEWPORT_DEBOUNCE_MS`→`VIS_REQUEST_DEBOUNCE_MS`, both 300) fire `requestVisualizations`. `sendVisRequest` **drops samples already cached** (`store.has`), **aborts the prior in-flight request**, re-ensures the job at most every **2 min** (`createStreamingSamplesVisJob`), then calls `generateStreamingSamplesVis(needed)` | POST `…/createStreamingSamplesVisJob` then `…/generateStreamingSamplesVis` fire **only after the scroll settles**; revisiting an already-loaded viewport issues **zero** `generateStreamingSamplesVis` calls (cache hit) |
| 6 | engine (`STREAMING_SAMPLES_VIS`) | Renders the one visualizer **in memory** for the requested `sample_identities` (redis + generic-process, **no** streaming-handler — see [09](09-job-catalog.md#streaming-samples-vis-streaming_samples_vis)); pushes per-sample results back over RabbitMQ → node-server | `kubectl get pods` → `streaming-samples-vis-<jobId>`, `redis-<jobId>`, `generic-process-<jobId>`; queue `<visArtifactId>-<userId>-streaming-samples-visualizations` |
| 7 | node-server → socket.io → web-ui | Results arrive as a **websocket push** (`source='streaming-samples'`), **not** the REST response. `handlePushMessage` filters by `visArtifactId`+`visualizationType`, `store.setMany(entries)`, flips `jobStatus→'ready'` | DevTools WS: `serverMessage` frames; subscribed cells re-render (spinner → image) with no page reload |
| 8 | web-ui (`StreamingSamplesVisStore`) | In-memory cache, **insertion-order / FIFO — not a true LRU** (`get()` doesn't bump recency); capacity `max(pageSize*5, 50)`, `pageSize=rows*cols`. `evictIfNeeded` **never evicts keys with active subscribers** (mounted cells ⊇ visible, via overscan) | Scroll far away then back → evicted samples re-stream (`generateStreamingSamplesVis` again); on-screen cells never blank due to eviction |

### Collection-grid failure modes & gotchas
- **`Loading visualizations…` never resolves / indexing stuck**: the collection ES
  index isn't progressing — the badge `Indexing… 0 / N` stays at 0 and
  `streaming-samples-vis-<jobId>` sits idle on its queue (front-end isn't driving
  requests). See [07-failure-modes.md](07-failure-modes.md).
- **Grid "keeps refreshing" while indexing (BF-1060, fixed):** while
  `status:'building'`, the dialog folds the live `esIndexedCount` into the
  sample-page key and polls every ~2s, so the first page reorders each tick. The grid
  used to `store.clear()` on **every** visible-head change → blank + re-stream all
  visible cells every 2s. Fixed so the cache is cleared **only on model/visualizer
  change**, not on filter/sort/backfill reorder. **Verification:** returning to an
  already-viewed sort order must issue **0** `generateStreamingSamplesVis` calls (a
  cache hit); a re-stream on every head change is the regression.
- **Stale visualizer/run**: per-sample `has_error` ("Sample X does not exist in this
  session run") when `visArtifactId` is from a different run — see
  [09](09-job-catalog.md#streaming-samples-vis-streaming_samples_vis).
