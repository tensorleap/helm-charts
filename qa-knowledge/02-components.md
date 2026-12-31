# 02 · Components (deep reference)

What each component is, what it owns, and the concrete hooks a QA engineer uses to
observe and debug it. Pair with [03-data-flows.md](03-data-flows.md) for how they
interact during a run.

---

## web-ui (React 19 SPA)

**What it is.** A Vite/TypeScript single-page app (MUI + Tailwind + Emotion). Users
explore evaluated models: dashboards composed of **dashlets** (Population
Exploration scatter, Analytics charts), version control with
experiment history, model-population insights/issues, a network/architecture
editor, model tests, sample collections, and code-integration assets.

**Routing.** `react-router-dom` v7 `BrowserRouter` with a runtime `basename`
(injected via a `<base href>` by the nginx router image at serve time).
Top-level routes: `/project/:cid/*`, `/team-management` (admin), `/welcome`,
`/flags`, `/conflict-users`, `/authorization-request`, `/init-trial/*`,
`/login`, `/signup`; `/` → `/project`. **In-project navigation is mostly
query-param driven:** `dashboard=<cid>` selects the active dashboard,
`selected-version=<id>`, plus serialized `state`/`dashstate` digests. The one
path-segment exception: the drawer (Insights/Tests/Collections/Reports — the
`Issues` tab still exists in code but is no longer wired into the visible tab
list, see 06-ui-inspection.md) is selected by a `/panel/<tab>` segment appended
to the tab path (`useSelectedUrlTab`).
→ Verify navigation by URL **query params** (plus the `/panel/<tab>` segment
for the drawer).

**Auth.** `AuthProviderLoader` calls `getAuthProvider()` to pick **KeycloakProvider**
(OIDC, realm `tensorleap`, client `tensorleap-client`, check-sso + PKCE) or
**LocalProvider** (`demo@demo.ai`, no IdP) when the server reports
`authProvider === Local`. First-ever user → `register()` (when `getAuthStatus()`
returns `NoUsers`); otherwise `login()`.

**Data paths.**
- ES-derived data (statistics, charts/dashlets, confusion matrix, insights,
  versions, field values) → **always via node-server REST** `/api/v2`. The
  browser never talks to Elasticsearch directly.
- Bucket **reads** (visualization blobs/images) → **directly by URL**,
  same-origin via the `/session` ingress path (`clientStoragePrefixUrl`).
- Bucket **writes** (clustering JSON, uploads) → PUT to a **presigned URL**
  obtained from `getSignedUrl`/`getUploadSignedUrl`.
- Live updates → **socket.io** (`/socket.io`, event `serverMessage`).

**Runtime base URL** is derived from `window.location` + injected `<base href>`,
**not** an env var. The dev Vite server runs on `:3000` and proxies `/api`,
`/auth`, `/socket.io` → `:4000` and `/session` → `:4589`.

**QA hooks — see [06-ui-inspection.md](06-ui-inspection.md) for the full selector
catalog.** Quick facts:
- The Guiding Tour feature (and its `TOUR_SELECTORS_ENUM` stable `id`s —
  `analytics-dashlet`, `population-exploration-dashlet`, `version-control-pane`,
  `add-new-dashboard-button`, etc.) was **removed entirely**; those ids are gone
  and were not replaced. Most dashboard/navigation areas now have **no stable
  selector** — fall back to visible text/tooltip title/DOM position (see the
  per-area table in 06-ui-inspection.md).
- `data-testid` is **sparse** (applied: `editor-file-name-row`,
  `editor-rename-file-input`, `edit-button`/`save-changes-button`/
  `discard-changes-button`, `full-screen-button`, `expand-node-details`,
  `custom-visualization-filter-bar-expand`). Do not rely on `src/test-ids.ts`.
- Version-control row actions: a few keep a dedicated **`aria-label`**
  (`Make this the active version`, `Expand experiment`/`Collapse experiment`,
  `Different evaluation generation`); the rest (Open/Delete version, Export model,
  Evaluate variants, Delete experiment) live behind a kebab menu
  (`aria-label="More actions"`, `src/version-control/VersionRowMenu.tsx`) — match
  the visible `MenuItem` text instead.
- Dashlet grids are **MUI X DataGridPro** → target `.MuiDataGrid-row`,
  `[role="row"]`, `[data-field]`, `role="gridcell"`.
- Auth header is **`KBearer <jwt>`** (not `Bearer`); 401 → session-expired
  dialog; 409 → redirect to `/conflict-users` + reload.

---

## node-server (Express / tsoa API server)

**What it is.** The TypeScript/Node "brain". One image, two modes selected by env:
the long-lived **HTTP+WebSocket server** (default), or a one-shot **in-pod node-job
runner** when `JOB_TYPE`/`JOB_ID` are set (`isProcessJob()`).

**Owns:**
- The tsoa REST API under **`/api/v2`** (25 controllers, mostly POST).
- All MongoDB entities via a scoped-collection layer (scopes add unique compound
  indexes: `{cid}`, `{cid,teamId}`, `{cid,teamId,projectId}`).
- Elasticsearch **aggregation queries** that build chart/dashlet data on demand.
- MinIO bucket reads/writes (job request JSON, weights, settings JSON, artifacts,
  presigned URLs).
- **Creation of engine & node k8s Jobs** from ConfigMap templates, with resource
  sizing from "auto-settings" + machine types.
- The RabbitMQ **consumer** (single durable queue `feedback`) and the **socket.io**
  server.
- **Python packages (dependency builds)** — `PythonPackagesController`
  (`/api/v2/pythonPackages/{getStatus,startRequirementsCheck,getRequirementsCheck}`,
  jwt). A requirements check runs a k8s Job from ConfigMap
  `python-packages-check-job-template-cm` (label `pythonPackagesCheck=true`, only
  rendered when `global.pythonPackages.enabled` + `path`). Results are typed kinds
  (`ok`, `folder_not_found`, `folder_empty`, `missing`, `wrong_platform`,
  `collision`, `no_source`, `index_unreachable|auth|cert`). A failed dependency build
  surfaces its result as the job-failure notification (`failureInfo.pythonPackages`,
  from the `image-dependencies-builder` container) instead of the generic message.
  Engine settings group `PYTHON_PACKAGES` (`PIP_INDEX_*`, `PYTHON_PACKAGES_DIR*`);
  secret setting values are now masked in the settings API response.
- Keycloak bearer validation; local JWT; API-key (CLI) bearer.

**Health & probes.** `GET /api/v2/monitor/healthCheck` → 200 with
`allModules: [{name: 'rabbitmq'|'mongo'|'elastic', status, error}]`; **503** if any
module is down. This is the **readiness** probe target only; liveness hits
`GET /api/v2/monitor/alive` (always 200 while the event loop responds), so a
downed dependency marks the pod unready without restart-looping it.

**REST surface (selected, all under `/api/v2`):**
- `/auth` — login, localAuth, whoAmI, getAuthStatus, getAuthProvider, keygen,
  getApiKeyByCode, activate, startTrial, refreshLocalAuth, resolveConcurrentUsersConflict, logout
- `/projects` — addProject, updateProjectMeta, getProjects, loadModel, deleteProject,
  getCurrentProjectVersion, getColorSupplierData *(importProject/exportProject/
  uploadProject/downloadProject were removed — see the `leap projects` note below)*
- `/versions` — push, pushOverride, initExperiment, loadVersion, getVersionModelGraph,
  setActiveVersion, get*SlimVersions, getCodeSnapshotUploadUrl, tagModel, deleteVersion,
  getVersionsEpochs *(the model graph is fetched separately from `loadVersion` — see
  below)*
- `/jobs` — getSlimJobs, getTeamJobs, getJobLogs, stopJob, terminateJob, terminateAllJobs, warmup
- `/evaluate` — evaluate, continueEvaluate, resetEvaluate, updateEvaluateArtifact, continueUpdateEvaluate
- `/sessionmetrics` — getXYChart, getHeatmapChart, getTableChart, getConfusionMatrixTable,
  getRoc, getPrCurve, getF1Score, getSampleEnrichment, getFieldsValues *(ES-backed dashlet data)*
- `/dashboards` — addDashboard, getDashboard, getProjectDashboards, updateDashboard,
  deleteDashboard, getDashletFields, calcPopulationExplorationDigest
- `/visualizations` — populationExploration, sampleAnalysis, fetchSimilar,
  createSamplesVisualizations, getScatterSampleVisualizations, getVisualization
  (web-ui no longer calls `sampleAnalysis`; the route is still served)
- `/comparisons` — getVersionComparison (a version's stored progress against the
  previous one; see [03-data-flows.md](03-data-flows.md))
- `/insights`, `/insightsSettings`, `/datasetcuration`, `/sample-collection`,
  `/sessions-tests`, `/issues`, `/notifications`, `/teams`, `/users`, `/settings`,
  `/secret-manager`, `/metadata`, `/projectstate`, `/monitor/healthCheck` (GET)
- `/ai-access` — getAiAccess, setAiAccess (admin-gated AI-assistant data-access
  policy: install-level default + optional per-project override/block, gating
  reads from `/dashboards`, `/sessionmetrics` (via `modelmetrics`), and
  `/sample-collection`; now exposed in web-ui via the MAIN MENU → "AI ACCESS"
  item (admin-only) opening `AiAccessDialog.tsx`)
- `/sample-collection/exportSamplesCsv` — streams the metadata table (a
  sample collection or a version's samples, with its current sort/filters) as
  `text/csv`, page by page from Elasticsearch (`SAMPLES_CSV_EXPORT_PAGE_SIZE`,
  default 5000). A view over `SAMPLES_CSV_EXPORT_MAX_ROWS` (default 250000)
  is refused with its row count unless the client caps `maxRows`; more than
  `SAMPLES_CSV_EXPORT_MAX_CONCURRENT` (default 2) exports in flight gets a
  429. Driven from web-ui's `CollectionMetadataTable.tsx` via
  `samplesCsvExportApi.ts` → the shared `DownloadManagerContext` (download
  progress panel), not a direct bucket presigned URL.
- `/sample-collection/getPopulationCsvColumns` / `exportPopulationCsv` — the
  Population Exploration dashlet's samples download: the version's filtered
  population streamed as CSV straight from Elasticsearch, no row cap, only the
  samples the shown latent space covers (`populationCsv.ts`,
  `latentSpaceSamples.ts`). Same AI-access `sampleRows` gate and export slots
  as the samples export. Web-ui: `populationCsvApi.ts`.
- `/stored-csv` — getStoredCsvColumns (`{columns, defaultColumns, fileSize}`),
  exportStoredCsv (streams an engine-written `.csv`/`.csv.zip`/`.csv.tar.gz`
  from project storage with only the requested `columns`; JWT + AI-access
  `sampleRows` gate; shares the samples-CSV export concurrency slots, so it can
  also get 429). Driven from web-ui `CsvColumnsDownload.tsx`/`storedCsvApi.ts`
  (column picker, sample id by default).
- `/analysis-export` — listTargets, exportAnalysis, getSampleAssets — a
  versioned public contract (`ANALYSIS_EXPORT_CONTRACT_VERSION`) consumed by
  the external `tensorleap-analysis` skill, not the web-ui
- `/mcp` — a stateless MCP (Model Context Protocol) server over HTTP
  (`src/mcp/router.ts`, mounted as `apiV2Router.use('/mcp', mcpRouter)` →
  `POST /api/v2/mcp`), gated by the same bearer auth as every other `/api/v2`
  route (`expressAuthentication(req, 'jwt', ['not-demo'])` — demo accounts
  excluded, nothing else special). `leap mcp` (leap-cli) is now a thin bridge
  that relays this endpoint's tools/resources/prompts over stdio to an AI
  assistant, adding two local tools: `tl_export_analysis` (writes the
  analysis to disk) and `tl_publish_report` (uploads a finished report;
  posts `report.json` as structured `content` to node-server's
  `analysis-reports/publish` — the older `html`/`markdown`/`json` fields are
  deprecated/refused; `SKILLS_LEVEL` is now 6 (`src/metadata/logic.ts`) — bumped
  for MCP tools added since: `tl_run_insights` on a slice, Label Next, insight
  settings, tests, synthetic data, and level 6 `tl_compare_versions`, which
  replaces `tl_compare_link`: it computes, stores and returns a version's
  progress against the previous one, also writes `note`/`fixes`/`group`, and
  for any other pair returns only a `?compare=<reference>..<candidate>` link;
  naming the previous version with nothing stored for the pair adds that link to
  the answer. "Previous" skips versions without an analysis report, and after
  an evaluation the MCP instructions tell the assistant to write and publish the
  report unasked)
  (`leap-cli/pkg/mcp/server.go`, `tools_export.go`, `tools_publish.go`);
  node-server itself owns the tool implementations
  (`src/mcp/tools/{annotations,code,insights,insightSettings,jobs,labeling,
  comparisons,query,samples,synthetic,targets,tests}.ts`). Still agent-tooling by
  intent, not a product feature — but unlike `/analysis-export`, it is now a
  directly-callable authenticated HTTP surface, not merely a CLI-internal
  bridge. **No longer read-only (BF-1419):** some tools change team data,
  acting as the calling user (tool annotations `startsJob` / `safeWrite` /
  `mayDelete` in `tools/annotations.ts`): `tl_label_next` starts a Label Next
  (Labeling Recommendation) job, read back with `tl_get_label_next`;
  `tl_run_insights` runs Generate Insights on filters (always adds, never
  deletes); `tl_update_insight_settings` edits the shared Failure Mode
  Settings (`tl_get_insight_settings` reads them); `tl_regenerate_insights`
  re-runs failure modes over all data with `mode` `add` (keeps the current
  ones) or `replace` (deletes them) — `replace` without `confirm: true` starts
  nothing and returns `reason: 'needs-confirmation'` + `wouldDelete` (the
  `replaceInsightsPreview` counts); `tl_create_test` creates a project test
  (from a Failure Mode's suggested tests or manual), deduped against an
  identical existing test, and `tl_list_tests` reads tests with per-version
  results. Job-starting tools return an already-running identical job
  (`reason: 'already-running'`, `runningJob` in `tools/jobs.ts`) instead of
  starting a second one. Approving insights and running evaluations are still
  not MCP actions. (Also newly registered in this merge but not detailed
  here: `tools/synthetic.ts`'s `tl_start_synthetic`/`tl_get_synthetic` —
  see open gaps.)

**Links handed to users** (MCP tool links, `analysis-export`, and
`analysis-reports/publish`'s `link`) start at `users.uiOrigin`, the address the
user's browser last opened the UI at (saved on `auth/login` / `auth/whoAmI`,
`src/users/uiOrigin.ts`), falling back to the request's own origin
(`uiBaseFor`, `src/mcp/context.ts`). `tl_publish_report` returns that `link`,
or builds one from `linkPath` against an older server.

**Mongo collections** (`db: tensorleap`): `jobs`, `versions`, `projects`, `users`,
`teams`, `notifications`, `dashboards`, `visualizations`, `insights`,
`insightsSettings`, `insightContainerLabels`, `models`, `codesnapshots`,
`exportedmodels`, `samplecollection`, `secretmanager`, `generatedLabels`,
`syntheticdata`, `datasetbalancing`, `datasetsplitting`, `domaingap`,
`unlabeledanalysis`, `manualinsights`, `issues`,
`tests`, `externalepochdata`, `projectstate`, `system_settings`,
`system_metadata`, `db_metadata`, `analysisreports`, `versioncomparisons`.

**Key relations.** team → project → version (chain via
`versions.experimentId`/`parentVersionId`); `version.codeSnapshotId → codesnapshots`;
`job.{teamId,projectId,versionId,experimentId,modelId,processId}`;
`version.resources → {inference_artifact_id, vis_artifact_id, es_model_id,
es_metrics_index, es_inspection_index}` (links a version to its bucket artifacts +
ES indices). **`dashboards.items` stores only dashlet config**, not chart data.
**A version's model graph is not on the `versions` document** — it lives in blob
storage at `organizations/<team>/projects/<proj>/versions/<versionId>/model_graph.json`
(written by the engine's import-model worker, read via node-server's
`getVersionModelGraph`); `undefined`/no blob means the version's model import
hasn't completed. (Migrated from an inline `versions.data` field.)

Versions can share an `inference_artifact_id`. A lookup by artifact id alone
takes the active one, else the newest (`findByInferenceArtifactIds`,
`node-server/src/versions/db.ts`); `getQueryScope` uses the requested
`versionIds` first, so an Updated version reads its own metric index.

**Elasticsearch index resolution (critical for "empty dashlet" debugging).**
Indices are **not** named by node-server — they come from the version doc's
`resources.es_metrics_index` / `es_inspection_index` (engine-assigned, prefixed by
projectId). To debug empty dashlets: `db.versions.find({},{resources:1})` →
`GET <ES>/_cat/indices`. Queries filter by `model._id.keyword = es_model_id`.
With no version selected, the scope now resolves to **empty** (it used to fall
back to a project-wide wildcard that leaked data across evaluations) — so an empty
state with no version is *intended*, not a bug.

**Auto-settings sizing.** Main/generic/slim/redis pod resources resolve from
engine-settings (`PRIORITIZE_AUTO_SETTINGS*`) vs a bucket `pods-settings` JSON at
`organizations/<team>/projects/<proj>/pods-settings/<versionId>/k8s_pods_settings.json`.
Per-dispatch, node-server uploads derived `k8s_engine_generic_settings.json` and
`k8s_engine_redis_settings.json`. Init jobs (PUSH/IMPORT_MODEL/DATASET_PARSE) get
near-unconstrained limits to avoid OOM. **GPU:** if a machine type lacks
`nvidia.com/gpu` or `num_gpus<=0`, node-server deletes the GPU limit and injects
`NVIDIA_VISIBLE_DEVICES=void` + `CUDA_VISIBLE_DEVICES=''` into the engine container.

**Key env vars** (`tensorleap-node-server-env-configmap` + `node-server-secrets`):
`PORT(4000)`, `MONGO_URI`, `RABBIT_URI`, `SUBSCRIBER_TOPIC=feedback`,
`ELASTIC_HOST`, `BUCKET_NAME`, `STORAGE_ENDPOINT`, `GATEWAY_URL`,
`KEYCLOAK_CLUSTER_URL/REALM/RESOURCE`, `ENABLE_KEYCLOAK_AUTH`, `DISABLE_AUTH`,
`NAMESPACE`, `TARGET_NAMESPACE`, `K8S_ENGINE_JOB_CONFIG(engine-job-config)`,
`MAX_ACTIVE_USERS`, `INSTALLED_SERVER_VERSION`. The config (convict) is validated
**strict at boot** — a bad/unknown env crashes startup.

**Log signatures** (pino JSON; set `PRETTY_LOGS=true`/`LOG_LEVEL=debug` locally):
`Server started {port:4000}`, `Connected to mongodb`, `Connected to RabbitMQ
server` + `activate consumer`, `WS client connected`, `WS Sending message to user`.

**`DISABLE_AUTH=true`** provisions `admin@tensorleap.local` and bypasses Keycloak —
intended for local/CI only; confirm it is **off** in any customer env you test.

---

## Engine family (engine, engine-generics, streaming-handler, orchestrator)

A Python distributed compute system. All in namespace `tensorleap`.

### Main engine pod (`python -m src_tensorleap.engine.run`)
- Reads its job payload JSON from the bucket URL in env **`JOB_PAYLOAD`**.
- Selects a worker by `JobTypeEnum`. **Evaluate** → `JobType=TRAINING` →
  `WorkerTrainer.evaluate()`.
- For TRAINING/ANALYZE/SYNTHETIC: via `Manager.run`, creates **per-job Redis**
  (Pod+Service), the **streaming-handler** Deployment, and the **generic-process**
  (engine-generics) Deployment. For PUSH/EXPORT_MODEL/DRY_RUN_GRAPH/STREAMING_SAMPLES_VIS:
  per-job Redis + a single generic-process pod.
- Builds/loads the **ONNX** model (`OnnxLeapModel`, via `onnxruntime` — the
  engine's TF/Keras stack was removed) and runs **batched inference** on
  samples popped from per-job Redis. Pushes result batches to the streaming
  queue.
- Runs a **`StreamingHandlerScaler` daemon thread** (this lives in the main pod,
  not the orchestrator) that scales the streaming-handler Deployment from
  push/pull counters (`ceil(pushed/pulled_per_instance)+3`, capped at 20,
  ramped ≤5 pods per tick; the orchestrator can lower a per-job reclaim cap).
- The **generic-pod** (engine-generics) count is sized separately by
  `WorkerEngineScheduler` from the engine's per-sample evaluate time. Two default-on
  feature flags (`common/feature_flags.py`) shape it: `SCALER_EVAL_DEVICE_TIME`
  (evaluate time includes a forward run on a device worker, so it no longer
  over-asks for max pods) and `GENERIC_SCALE_UP_STOCK_GUARD` (`_hold_one_pod_step`:
  a ±1-pod step is held while the ready-sample queue holds <2 / >4 scale intervals
  of stock, to stop add/remove flapping each tick).
- Evaluate-runtime perf pass (engine #2735, internal; no contract/queue-name change):
  new default-on off-switch env flags in `utils/envflags.py` — `EVAL_DROP_BODY_AFTER_READ`,
  `BLOB_PROMPT_DELETE`, `GENERIC_EMPTY_TURN_GENERATE_ONE`, `ORT_GPU_NO_INTRA_OP_SPIN`,
  `PROBE_CUDNN_HEURISTIC` (set `0` to restore old behaviour when A/B-ing a regression).
  Redis queue managers, `blob_payload_store.py`, `onnxmodel/session.py` were reworked
  internally; the Redis key/queue names in 03 were not re-verified against this rewrite (see GAPS).
  Follow-ups (engine #2748/#2749, internal): ORT GPU sessions are now settled before being
  dropped (`gpu_copies.py` `settle_session`/`session_teardown`), and a new default-on flag
  `NATIVE_CUDA_GRAPH` (`native_cuda_graph_enabled()`; `0` keeps the plain ORT session, no CUDA-graph switch).
- Publishes status (STARTED/FINISHED/FAILED) and messages to node-server over
  **RabbitMQ** (`FEEDBACK_TOPIC`); subscribes to a stop command on
  `SUBSCRIBER_TOPIC`.

### engine-generics (`generic-process` Deployment, `python -m src_tensorleap.engine.generic_processor`)
- Runs the **customer integration code** via code-loader: `preprocess` +
  `get_sample()` per sample index → pushes `DatasetSample` pickles to the dataset
  ready queue.
- In **dedicated-metrics mode**: pops metrics batches, runs `reporter.report_metrics`
  (customer metric functions) + loss, pushes results to the streaming queue.
- Self-sizes memory via `GenericMemoryAutoSizer` → writes to Redis key
  `memory_update:generic:<job_id>` and a bucket `pods_settings` JSON.
- Optional **fork model**: warms `pre_process` once per pod, forks to C children
  when `n_generic_instances>1` (default 1 = no fork). Init container copies code
  to a shared volume.

### streaming-handler (`python -m src_tensorleap.engine.streaming_handler`, ENGINE image)
- Polls all `streaming_*_<job_id>_queue` Redis keys in bulk (up to
  `STREAMING_BULK_SIZE` docs, default 1000, or every 20s).
- Writes **metrics + metadata → Elasticsearch** (`es_metrics_index`) **always**.
- Writes **latent-space vectors → bucket** (via `LatentSpaceDBManager`) **only for
  "evaluate" queues** (`streaming_evaluate_*`); training queues get ES only.
- Sanitizes `NaN → None` (ES rejects `NaN` and would drop the whole doc).
- Memory request/limit computed from the measured streaming payload size and pod
  concurrency (`STREAMING_HANDLER_MEMORY_REQUEST/_LIMIT` env override); up to 20
  replicas/job; grace period 60s.

### orchestrator (`engine-orchestrator` Deployment, `python -m src_tensorleap.engine.engine_scheduler`)
- The **only static engine workload**. Uses the `deployment-manager`
  ServiceAccount RBAC.
- Detects failed pods/jobs every interval (OOMKilled, ImagePullBackOff, Evicted,
  exit 137) and reports `failure_jobs_report` / `active_jobs_report` to node-server
  over RabbitMQ — so a job whose pod died before reporting is still marked FAILED.
- Scales the generic-process Deployment to `ceil(desired_workers/children_per_pod)`.
- Reads `memory_update:generic:<job_id>` from Redis and patches the Deployment
  memory (engine-generics lacks k8s RBAC, so it signals via Redis).
- **Does NOT manage per-job Redis queue rate** (that is the trainer's
  backpressure + the main-pod streaming scaler).

### Per-job Redis & its logical queues

One Redis pod `redis-<jobId>` (`redis:8.6-alpine`, port 6379,
`--maxmemory-policy noeviction`). DNS `redis-<jobId>.tensorleap.svc.cluster.local:6379`.

| Queue / key pattern | Direction | Carries |
|---|---|---|
| `dataset_<state>_to_generate_<job_id>` | engine → generic | sample IDs to fetch |
| `dataset_<state>_<job_id>_ready` | generic → engine | `DatasetSample` pickles |
| `metrics_<job_id>` | engine → generic | `RedisMetricsQueueElement` (dedicated-metrics mode) |
| `vis_calc_<job_id>` | engine → generic | visualizer batches (`visualizers_calculation`) |
| `streaming_evaluate_<job_id>_queue` / `streaming_training_<job_id>_queue` (optionally sharded: `..._s<n>_queue`) | generic/engine → streaming-handler | output docs (+ latent space for evaluate) |
| `hook_request_<job_id>` / `hook_ready_<job_id>` | engine ↔ generic | autoregressive rollout step-hook requests/responses |
| `scriptcommand_request_<job_id>` / `scriptcommand_response_<job_id>` | engine ↔ generic | script commands run against the in-pod user code |

Scaling/timing keys: `generic_children:<job_id>` (TTL 1800s),
`memory_update:generic:<job_id>`, `generic_process_ratio_<job_id>`,
`push_streaming_counter`, `pull_streaming_counter`, `eval_calc_time_<job_id>`.

### Engine log signatures (for pod-log assertions)

| Signal | Log line |
|---|---|
| job start | `starting engine worker...` then `Running job` (`job_type=…`) |
| per-job redis ready | `Per-job Redis ready` (with `redis_host`, `redis_port`) |
| generic deployment created | `deployment created` |
| job success | `Process done` then RabbitMQ `FINISHED` |
| job failure (unhandled) | `General Exception caught in run` then `FAILED` |
| streaming start | `Starting streaming handler service...` |
| streaming indexing | `indexing docs to elasticsearch` (+ `bulk`, `index`) |
| streaming ES failure | `failed to index docs to elasticsearch` (+ `err_vec`) |
| orchestrator scaling | `scaled generic-process deployment` |
| streaming scaler tick | `StreamingHandlerScaler tick` (+ pushed/pulled/desired) |
| OOM | orchestrator `Monitoring failed jobs` listing `OOM_KILLED` |
| backpressure | `max number of streaming objects in queue reached…` |
| pippin prebuild failure | sentinel file `/shared/logs/error_<GENERIC_CALCULATOR_IMAGE_TAG>.txt` |

**Key env vars to verify on pods:** engine — `JOB_PAYLOAD`, `ENGINE_IMAGE`,
`GENERIC_CALCULATOR_IMAGE(_TAG/_TAG_BASE)`, `REDIS_IMAGE`, `FEEDBACK_TOPIC`,
`SUBSCRIBER_TOPIC`, `ELASTIC_HOST`, `HMAC_ACCESS_KEY_ID/SECRET` (from
`minio-secret`, given directly to the engine job pod on local installs —
`charts/tensorleap/charts/engine/templates/engine-job-template-cm.yaml`);
generic — `JOB_PAYLOAD`, `REDIS_HOST`,
`REDIS_PORT`, `GENERIC_CALCULATOR_IMAGE_TAG`; streaming-handler — `REDIS_HOST`,
`REDIS_PORT`, `JOB_ID`, `HMAC_ACCESS_KEY_ID/SECRET`.

---

## Deployment / installer (`helm-charts`, `leap server` Go CLI)

**Charts.** `charts/tensorleap` (umbrella: engine, node-server, web-ui subcharts +
elasticsearch CR, minio, rabbitmq, keycloak, ingress-nginx, datadog) and
`charts/tensorleap-infra` (eck-operator → ES CRD, Zot, nvidia plugin). External
deps pinned exactly; bundled tarballs updated via `helm dependency build`.

**`leap server` subcommands** (`cmd/server/`): `install`
`[--local --yes --data-dir --tag --gpus --gpu-devices --port --python-packages-dir --container-runtime]`
(`--container-runtime docker|podman` picks the k3d host engine; default = saved engine in `manifests/params.yaml`, else `$DOCKER_HOST`, else Docker if it answers, else rootful Podman at `/run/podman/podman.sock`; see `docs/PODMAN.md`),
(`--python-packages-dir` = wheel folder, validated for existence/readability/`.whl` files, mounted read-only via `global.pythonPackages` hostPath or `existingClaim`; env `PYTHON_PACKAGES_DIR`), `upgrade`
(always latest; minor bump → reinstall; after a successful upgrade leap-cli prints the "Action required on upgrade" entries of the releases crossed, read from helm-charts `master`'s `RELEASE_NOTES.md` — override with `TL_RELEASE_NOTES_URL` — and saves them to `<data-dir>/next-steps.txt`; releases nobody assessed, or unreadable notes, are reported as not checked; `leap-cli pkg/releasenotes`, `cmd/server/upgrade_actions.go`), `reinstall`, `uninstall`
`[--purge|--cleanup|--clear-data|--custom]`,
`run`/`up`/`start`, `stop`/`down`, `check` *(stub — prints only "Check command")*,
`pack`/`pack-installation` (airgap), `create-manifest`, **`tools`** (embedded k3d +
kubectl pre-wired to context `k3d-tensorleap`), `reset-password <email> [--password]`
(execs into the Keycloak pod, sets a temporary password via `kcadm` and revokes the
user's sessions — the fallback when self-service email reset can't reach the relay),
`prepare [--data-dir]` (leap-cli-side, Unix-only: one-time root setup — tensorleap
group + membership, data dir, login-shell profile — so later `install`/`upgrade`
need no sudo; `install.sh` runs it automatically when installing the CLI with sudo
on Linux; `leap-cli cmd/server/prepare.go`).

**Self-service password reset.** The `tensorleap` Keycloak login theme
(ConfigMap `keycloak-tensorleap-theme`, mounted at `/opt/keycloak/themes/tensorleap`)
injects a "Forgot password?" link to web-ui `/reset-password`. node-server
`POST /api/v2/auth/requestPasswordReset` emails a 6-digit code via
`email-relay.tensorleap.ai` (needs outbound HTTPS; the user's email is sent to
Tensorleap), `confirmPasswordReset` sets the password and revokes sessions. No
egress → 503 `EMAIL_RESET_UNAVAILABLE` and the page shows the admin
`reset-password` command. (`node-server/src/auth/passwordReset.ts`)

**Single-gateway rule (for code-aware tests/repro):** all Helm ops go through
`pkg/helm`; k3d through `pkg/k3d`; docker through `pkg/docker`. Names/limits are
constants at the top of each package (`CLUSTER_NAME`, `KUBE_NAMESPACE`,
`DefaultHttpPort`).

**Host data paths** (`global.create_local_volumes=true`):
`/var/lib/tensorleap/standalone/{storage,storage/elasticsearch,storage/keycloak,registry,logs,manifests}`.
Base dir overridable with `leap server install --data-dir`.

---

## leap CLI + code-integration contract

**`leap` binary** = `leap-cli` command tree + the `leap server …` subtree imported
from `helm-charts`. Config at `~/.config/tensorleap/config.yaml`
(`current_env`, `envs.<name>.api_url`, `envs.<name>.api_key`; override with
`--config` or `TL_CLI_CONFIG_FILE`).

**Failed API calls** (status 400 and up, leap-cli #344): the error carries the
server's message — a 403 shows the message alone, others `<status>: <message>`
(`pkg/api/utils.go`).

**Commands relevant to QA:**
- `leap auth login [url] -k <apiKey>` (or `-u/-p`), `auth logout/select/whoami/license`.
- `leap push` — the central command: reads `leap.yaml`, bundles code into a tar.gz,
  parses it + imports/validates the model; flags `-n/--name`,
  `--type [JSON_TF2/ONNX/PB_TF2/H5_TF2]` (engine now hard-rejects every
  non-`ONNX` type at push — see [09-job-catalog.md](09-job-catalog.md#push-and-its-phases)),
  `--branch`, `--secretId`,
  `-m/--model-path` (`.onnx`, or a `.tar`/`.tar.gz` holding the `.onnx` plus its
  external weight-data files for models too large for one protobuf),
  `-e/--eval`, `-b/--batch <n|latest>` (needs `--eval`),
  **`-o/--overwrite <id|name>`** (NOT `--override`), `-u/--update {metadata|metric|metric_config|viz|samples|foundation}`
  (implies `--eval`; `samples` evaluates only newly added samples with the user's
  model but does **not** backfill foundation embeddings; `foundation` computes
  foundation-model embeddings for every sample missing them, old and new, without
  re-running the user's model — a GPU-only evaluation, see
  [09-job-catalog.md](09-job-catalog.md)), `--no-wait`, `--novis`, `--yes`. If
  the server has no active license (`GetEnvironmentInfo().noActiveLicense`,
  node-server `hasNoLicense`), the push still goes through but `--eval`/`-u`
  is silently dropped with a warning instead of the server refusing it
  (`leap-cli cmd/root_cmd/push.go` `skipEvalWithoutLicense`).
- `leap projects {create,init,list,select,info,delete,push,set-secret}`.
  (`copy`, `export`, `import`, and `publish` were all removed, along with the
  `leap hub` command group — there is now no way to move a project across envs
  via the CLI.)
- `leap run {list,logs <runId>,info <runId>,stop <runId…>}` — CLI view of engine jobs (filter by JobSubType / status); `stop` calls `terminateJob` and skips runs that already ended (`leap job stop` is an alias).
- `leap server …` — cluster lifecycle + embedded `kubectl`/`k3d`. `leap server install` without a license flag prints a one-time hint (`leap-cli cmd/server/utils.go` `handleLicenseAfterInstall`/`noLicenseHint`) telling the user to run `leap auth license -t <token>` before registering — only on a genuinely fresh server (`GetAuthStatus` reports `NO_USERS`); installing over an existing account prints nothing. With no license flag, `install`/`reinstall` apply a saved license (the account's own, else one another account on the machine shared) only on a fresh server; an expired own one is skipped, with a warning on a fresh server (`pkg/auth/saved_license.go` `ResolveWithSaved`). `install`/`reinstall` also save their closing lines (license hint, "Next" steps) to `<data-dir>/next-steps.txt` (`cmd/server/next_steps.go` `keepNextSteps`; file removed if a run printed none). The file is replaced atomically with mode 0664, so an upgrade by another OS user replaces it; if it can't be written or removed, a warning says it may hold an earlier run's text.

> There is **no** `leap dataset` command and **no** `leap_mapping.yaml`. The
> dataset/integration is the decorator-based `leap_integration.py` binder.

**`leap.yaml`** (workspace, at project root): `projectId`, `secretId`, `branch`,
`entryFile` (default `leap_integration.py`), `include[]`, `exclude[]`,
`pythonVersion`. Missing → push errors `cannot detect leap.yaml file`.

**Code-integration contract** (`code-loader`, `@tensorleap_*` decorators in
`leap_integration.py`): `tensorleap_load_model`, `tensorleap_preprocess`,
`tensorleap_input_encoder(name, channel_dim, foundation: Optional[FoundationInput]=None, frame_dim: Optional[int]=None)`,
`tensorleap_gt_encoder(name)`,
`tensorleap_custom_metric(name, direction, ...)` (return type may be
`List[float|int|None]`, `List[List[ConfusionMatrixElement]]`, the newer
`List[List[GlobalKpiElement]]` (a label + numerator/denominator pair per
sample, for set-level ratio KPIs like recall/IoU — aggregated engine-side in
`reporter.py`/`metricsaggregation.py` into a `global_kpis` doc field, bucketed
by `crc32(sample_id) % 32` so node-server can read a KPI's noise across
buckets; `code-loader/code_loader/contract/datasetclasses.py`), `NDArray[np.float32]`,
or a dict of these),
`tensorleap_custom_visualizer(name, visualizer_type: LeapDataType)`,
`tensorleap_custom_loss`, `tensorleap_metadata`, `tensorleap_integration_test`.
**ONNX only, on code-loader `master` but unreleased** (#341; the engine still pins
1.0.228): `tensorleap_load_model` must return an `onnxruntime.InferenceSession`
(the Keras-style `model(x)` call is gone), `tensorleap_custom_layer` /
`set_custom_layer` raise, and the experiment API uploads only `.onnx` files.
Encoder contract: `(idx, preprocess: PreprocessResponse) -> np.ndarray` of dtype
**float32**, except an input flagged `foundation=FoundationInput(...)` that is
**not** also wired into the model, which may return `uint8` when
`rgb_range=ImageRange.BYTE`; `channel_dim` must be `-1` or positive.
**`tensorleap_gt_encoder` (since code-loader 1.0.226, new)** has its own, wider
dtype rule instead of the float32-only one above: any of
`GROUND_TRUTH_DTYPES = (float32, uint8, uint16, uint32, int8, int16, int32,
int64)`, the same dtype for every sample (an empty/no-label return is exempt).
The probed dtype is recorded on the handler (`keeps_dtype=True`,
`code-loader/code_loader/contract/datasetclasses.py` `GroundTruthHandler.dtype`)
and travels through the platform unchanged (not upcast to float32); default
metrics/visualizers that need float arithmetic cast internally
(`code-loader/code_loader/default_metrics.py` `_float_ground_truth`,
`code-loader/code_loader/visualizers/default_visualizers.py`). A ground truth
set via the older, unvalidated `leap_binder.set_ground_truth` (no
`@tensorleap_gt_encoder`) still gets cast to float32 as before
(`code-loader/code_loader/inner_leap_binder/leapbinder.py` `set_ground_truth`).
`tensorleap_integration_test()` runs the whole binder locally — the cheapest
pre-push validation a QA engineer can run.

**Foundation embeddings** (new): at most one input per project may be flagged
`foundation=FoundationInput(rgb_range, rgb_channels, masks)` (code-loader
`leapbinder_decorators.py`); `check_dataset`/push-time validation runs an extra
`foundation_input` probe (`code-loader/code_loader/leaploader.py`) checking dtype,
rank (2/3/4-D, `frame_dim` picks the middle frame of a 4-D sample), channel count,
and pixel-range sanity. On the engine side this drives a separate GPU encoder pass
(SigLIP2/OWLv2) producing extra latent-space columns — see
[09-job-catalog.md](09-job-catalog.md) and `engine/docs/foundation-encoders.md`
(source of truth for the encoder internals, not duplicated here).

**Instance mask shape contract** (new): `tensorleap_instances_masks_encoder`/
`tensorleap_false_positive_instances_encoder`'s mask must be one 2-D H x W
grid — the input's size or a coarser grid with the same aspect ratio; an
extra size-1 axis, per-channel copies, 1-D, or a mismatched-aspect-ratio grid
all raise a descriptive error (`instance_mask_contract.py`:
`instance_mask_shape_error`/`mask_size_error`). Checked both in the decorator
(a project pushed before this check keeps working — only the integration's
own top-level call is validated, not a call from inside another Tensorleap
function) and as a new `instance_masks` push-time test payload
(`LeapLoader._check_instance_masks`, `code-loader/code_loader/leaploader.py`).

**Local-run-only metric/loss checks** (new, `metric_local_checks.py`, called
from the decorators only off-platform): (1) **float16** — the engine
downcasts float32/float64 tensors to float16 before metrics/losses run; a
function whose result is only non-finite under float16 (not float32) now
fails locally instead of silently passing platform-side. (2) **one value per
sample** — a metric that returns one value per *batch* instead of per
*sample* looks identical to a correct one when called on a single sample (as
the integration test does); this reruns it on a doubled-up sample and expects
two matching values, catching the mismatch the engine's `metric_router.
check_metric_type` would otherwise silently drop with just a metric warning.

Enums: `LeapDataType {Image,Text,Graph,HorizontalBar,ImageMask,TextMask,
ImageWithBBox,ImageWithHeatmap,Video,Audio,PointCloud}`; `MetricDirection {Upward,Downward}`;
`DataStateType {training,validation,test,unlabeled,additional}`;
`DatasetMetadataType {float,string,int,boolean}`.
