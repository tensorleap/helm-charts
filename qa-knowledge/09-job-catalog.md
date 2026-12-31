# 09 · Job catalog (every non-Evaluate job)

One entry per job a QA engineer will see, beyond the Evaluate flow already covered
in [03-data-flows.md](03-data-flows.md). For each: trigger → engine job type &
worker → what it spawns → where data lands → the observables that prove it ran →
how it renders in the UI.

> Read [04-job-types-and-lifecycle.md](04-job-types-and-lifecycle.md) first for the
> status lifecycle, k8s naming rule (`formatString(subType||type)-<jobId>`), and
> label selectors. All jobs are created via the **k8s API**, dispatched in the
> engine pod by `JOB_PAYLOAD`, and report back over RabbitMQ.

---

## ⚠️ The single most useful QA heuristic: what a job spawns

The engine **job type** (not the UI subType) decides what pods appear. Watch
`kubectl -n tensorleap get pod,deploy,svc -l jobId=<jobId>` and you can tell at a
glance what *should* be there:

| Engine job type | Spawns (besides the main/worker pod) | Job subTypes that use it |
|---|---|---|
| `TRAINING` | per-job **redis** + **generic-process (N)** + **streaming-handler** | Evaluate, Update Evaluate |
| `ANALYZE` | per-job **redis** + **generic-process (1 or N)** + **streaming-handler** | Sample Analysis (1), Visualizers Calculation (N), Domain Gap |
| `SYNTHETIC` (engine type) | per-job **redis** + **generic-process (1)** + **streaming-handler** | Synthetic Data Generation — **auto mode only** (`generateAutoSyntheticData`; the manual calibration mode is `SLIM_LS`) |
| `PUSH` | per-job **redis** + **generic-process (1)**, **no** streaming-handler | Push (= Code Parse + Import Model + Graph Validate phases) |
| `EXPORT_MODEL` | per-job **redis** + **generic-process (1)**, no streaming-handler | Export Model |
| `DRY_RUN_GRAPH` | per-job **redis** + **generic-process (1)**, no streaming-handler | Graph Validate |
| `STREAMING_SAMPLES_VIS` | per-job **redis** + **generic-process (1)**, no streaming-handler | Streaming Samples Vis |
| `SLIM_LS` | **NOTHING** — one single `SLIM` pod | **Population Exploration, Fetch Similar, Generate Insights, Dataset Balancing, Synthetic Data Generation (manual/calibration), Labeling Recommendation, Splitting, Unlabeled Analysis, Fix Aggressor (manual insight)** |
| `ANALYZE_GRAPH` | **NOTHING** — engine main pod only | (graph static analysis, a phase of import) — **`WorkerGraphAnalyzer` was deleted in the TF/Keras→ONNX cutover with no replacement dispatch registered**; the engine now raises `ValueError('Unsupported job_type')` for any `ANALYZE_GRAPH` job (`manager.py`'s `JobTypeEnum` dispatch no longer has a case for it). The contract enum value stays (cross-repo removal is separate). Open gap: unconfirmed whether anything still sends this job type in practice — see GAPS.md. |
| `WARMUP` | a sleep-placeholder GPU **Job** (`engine-warmup-*`) | Warmup |

**SLIM_LS is the big one to internalize:** nine different SLIM_LS request types run as a
*single* `SLIM_LS` pod. If you expect `redis-<jobId>`/`generic-process`/`streaming-handler`
for a Population Exploration or Insights job, you'll think it's broken — there
won't be any. The defining observable for SLIM_LS is "exactly one engine pod
labeled `jobType=SLIM_LS`, no companions" (and `hasWorker=false`).

---

## Master matrix

> **UI render (success selector) column:** the Guiding Tour feature and its
> `TOUR_SELECTORS_ENUM` stable `id`s were removed (not replaced) since this
> column was first written. Entries below marked "no stable id" have no
> selector any more — locate by visible label/content instead (see
> 06-ui-inspection.md). `.insight-card` is a **className**, not an id — use
> a class selector, not `#insight-card`.

| UI subType | Engine type | Worker | k8s Job name | Data destinations | UI render (success selector) |
|---|---|---|---|---|---|
| Sample Analysis | `ANALYZE` | `WorkerAnalyzer._sample_analysis` | `sample-analysis-<jobId>` | mongo `visualizations`; bucket `vis/<vis_artifact_id>/sample_analysis/payloads/<guid>` | no UI surface (removed, web-ui #3702) |
| Visualizers Calculation | `ANALYZE` | `WorkerAnalyzer._visualizers_calculation` | `visualizers-calculation-<jobId>` | bucket `vis/<vis_artifact_id>/sample_visualizers/*` + `visualizer_names.json` | no stable id — tiles in the Population Exploration right panel |
| Domain Gap | `ANALYZE` | `WorkerAnalyzer._domain_gap` → `DomainGapJobRunner` | `domain-gap-<jobId>` | mongo `domaingap`; bucket `vis/<vis_artifact_id>/domain_gap/<digest>/{stats.json, cluster.json, heatmaps.json + heatmaps}` | row in DS Curation → DOMAIN GAP tab grid |
| Population Exploration | `SLIM_LS` | `WorkerSlimLSOps.population_exploration` | `population-exploration-<jobId>` | bucket `vis/<vis_artifact_id>/population_exploration/digest/<digest>/scatter.json` | no stable id — scatter dots in the PE dashlet |
| Fetch Similar | `SLIM_LS` | `WorkerSlimLSOps.create_cluster_filter` | `fetch-similar-<jobId>` | bucket `vis/<vis_artifact_id>/fetch_similar/<digest>/cluster.json` | no stable id — filter chip + highlight in the PE scatter |
| Generate Insights | `SLIM_LS` | `WorkerSlimLSOps.insights_calculation` | `generate-insights-<jobId>` | mongo `insights` + `versions.resources.csv_blob_path`; reads ES `es_metrics_index` | `.insight-card` (className) cards in the insights list |
| Dataset Balancing | `SLIM_LS` | `WorkerSlimLSOps.dataset_balancing` | `dataset-balancing-<jobId>` | mongo `datasetbalancing`; bucket `digest_<d>/dataset_balancing/*` | row in DS Curation → PRUNING tab grid |
| Synthetic Data Generation (manual) | `SLIM_LS` | `WorkerSlimLSOps.synthetic_calibration` | `synthetic-data-generation-<jobId>` | mongo `syntheticdata`; bucket `digest_<d>/synthetic-calibration/{next,best}_trials.csv` + `synthetic_top_panel.json` | row in DS Curation → SYNTHETIC tab grid |
| Synthetic Data Generation (auto) | `SYNTHETIC` | `WorkerSyntheticJob` | `synthetic-data-generation-<jobId>` (same subType label as manual) | mongo `syntheticdata` (shared collection with manual); bucket `synthetic_top_panel.json` | row in DS Curation → SYNTHETIC tab grid |
| Labeling Recommendation | `SLIM_LS` | `WorkerSlimLSOps.labeling_recommendation` | `labeling-recommendation-<jobId>` | mongo `generatedLabels`; bucket `digest_<d>/labeling/*` | row in DS Curation → LABEL NEXT tab grid |
| Splitting | `SLIM_LS` | `WorkerSlimLSOps.resplitting` | `splitting-<jobId>` | mongo `datasetsplitting`; bucket `digest_<d>/resplitting/{<jobUid>.csv, resplitting_cluster_filter.json}` | row in DS Curation → SPLITTING tab grid |
| Unlabeled Analysis | `SLIM_LS` | `WorkerSlimLSOps.unlabeled_analysis_task` → `UnlabeledAnalysis.run_unlabeled_analysis` | `unlabeled-analysis-<jobId>` | mongo `unlabeledanalysis`; bucket `vis/<vis_artifact_id>/unlabeled_analysis/<jobId>/stats.json` (analysis_id = jobId, **not** the `digest_<d>` pattern) | row in DS Curation → UNLABELED (`UNLABELED_ANALYSIS` tab value) grid; optional dashboard top panel |
| Fix Aggressor (manual insight) | `SLIM_LS` | `WorkerSlimLSOps.manual_insight` | `fix-aggressor-<jobId>` (k8s name from subType `Fix Aggressor`) | mongo `manualinsights`; bucket `digest_<d>/manual_insights/<jobId>.json` (a `LowPerformanceInsight` JSON) | DS Curation dialog's **MANUAL_INSIGHT** tab |
| Push | `PUSH` | `WorkerPush` (CodeParser+ImportModel+ValidateAssets) | `push-<jobId>` | mongo `codesnapshots`,`versions`,`models`; bucket model artifacts | Version Control state PUSHING→PUSHED |
| Export Model | `EXPORT_MODEL` | `WorkerExportModel` | `export-model-<jobId>` | mongo `exportedmodels`; bucket exported file | exported-models list per version |
| Graph Validate | `DRY_RUN_GRAPH` | `WorkerGraphValidator` | `graph-validate-<jobId>` | mongo `versions.graphValidationData` | network-editor markers / push state |
| (Graph analyze) | `ANALYZE_GRAPH` | ~~`WorkerGraphAnalyzer`~~ **deleted** — engine now errors on this job type | `analyze-graph-<jobId>` | none persisted (pushed to UI) | network-editor node shapes/types |
| Streaming Samples Vis | `STREAMING_SAMPLES_VIS` | `WorkerStreamingSamplesVis` + `StreamingVisRunner` | `streaming-samples-vis-<jobId>` | none (in-memory push to UI) | live visualizer preview (source `streaming-samples`) |
| Warmup | k8s placeholder Job | sleep pod (engine `WARMUP` branch is a no-op) | `engine-warmup-<teamId>-<machineTypeId>` | none (reserves GPU capacity) | no UI surface |
| Evaluate *(see [03](03-data-flows.md))* | `TRAINING` | `WorkerTrainer` | `evaluate-<jobId>` | ES `es_metrics_index` + bucket latent space | dashlets render with data |

---

## ANALYZE family

### Sample Analysis
- **No UI (web-ui #3702):** the dashlet can't be added and the Analyze sample buttons are gone; don't test it through the UI.
- **Trigger (API only):** `POST /visualizations/sampleAnalysis` `{versionId, projectId, sampleIdentity, algo}`.
- **Spawns:** redis + generic-process(1) + streaming-handler + scaler thread.
- **Observables:** `kubectl get pods -l jobId=<jobId>` → MAIN + redis + 1 generic-process + streaming-handler; new mongo `visualizations` doc `type='sample_analysis'`; bucket payload under `vis/<vis_artifact_id>/sample_analysis/payloads/<guid>`; job FINISHED.
- **Success:** job FINISHED + `visualizations` doc + viz blob; nothing renders in web-ui.
- **Failure:** visualizer crash → a `TextData "Visualizer has crashed"` item but **job still FINISHED**; missing weights → degraded activation maps; pod scheduling failure → FAILED.

### Visualizers Calculation
- **Trigger:** Population Exploration dashlet → **Visualize** button (no stable `id` any more — the Guiding Tour feature and its `TOUR_SELECTORS_ENUM` ids were removed; locate by visible label, see 06-ui-inspection.md) after selecting samples → `POST /visualizations/createSamplesVisualizations`; refresh bumps `sample_visualizers_revision`.
- **Spawns:** redis + generic-process **(N replicas** = internal "visualizers" process count → visible fan-out**)** + streaming-handler + scaler.
- **Observables:** k8s `visualizers-calculation-<jobId>`; multiple generic-process pods for the jobId; redis work queue `vis_calc_<jobId>` drains to 0; per-sample blobs + `visualizer_names.json` in bucket; `wait_for_all_vis_processes` completes ≤300s.
- **Dedup:** concurrent duplicate → HTTP **208 AlreadyReported**.
- **Failure:** queue not drained in 300s → timeout; under-scheduled replicas (small cluster) → stuck queue; individual visualizer crash → `has_error` item, job still completes.
- **Domain-gap context:** when the request carries a `domain_gap_id`, the same worker renders only the MISSING assets per sample (regular visualization and/or domain-gap heatmap) and refreshes `heatmaps.json`; heatmap render failures (e.g. `NoUsableLayersError` — no usable spatial layers) never fail the job, they're logged and skipped.

### Domain Gap  *(new ANALYZE subtype)*
- **Trigger:** DS Curation → **DOMAIN GAP** tab → `POST /datasetcuration/generateDomainGap` `{projectId, versionId, groupAFilters, groupBFilters}`. UI validation blocks: "No model selected", and each domain needs ≥1 filter ("Domain #1/#2 needs at least one filter"). `subType='Domain Gap'`, engine `analyze_type=domain_gap`, `preferCpu=false`.
- **What it does** (`DomainGapJobRunner`): stats → A∪B population exploration → adapter → heatmaps, all **persisted to the blob dir** `vis/<vis_artifact_id>/domain_gap/<digest>/` (`stats.json`, `cluster.json`, `heatmaps.json` + heatmaps) — **no push message**; node-server reads the blobs on the standard FINISHED job-status update. `population_exploration_n_samples` is pinned to 2000 to match the PE dashlet default, so the inline scatter lands under the digest the dashlet later mints. During the stats stage it also best-effort stamps a `domainGap.<dg_id>` A/B affiliation field directly onto the version's ES metric index (`stamp_domain_gap_affiliation`, `domain_gap_job.py`) — an additional, non-fatal side write alongside the blob outputs.
- **Fails before any pod** (`findDomainGapRejection`,
  `node-server/src/dataset-curation/domainGapPrecheck.ts`): identical A and B
  filters, or a group that ES counts as empty or under 30 samples. The job is
  inserted and marked FAILED with a notification naming the reason; no engine pod
  is spawned. If the pre-check itself can't count, the engine decides.
- **Outputs:** mongo `domaingap` entity (jobId ref); the tab row exposes stats/filter download URLs only when the files exist (`hasStatsFile`/`hasFilterFile`).
- **Success:** job FINISHED + `stats.json` in the bucket + a new row in the DOMAIN GAP tab's DataGridPro.

---

## SLIM_LS family (single pod — no redis/generic/streaming)

> Common to all: `kubectl get pods -l jobId=<jobId>` shows **one** engine pod
> `jobType=SLIM_LS`, **no** companions; `JOB_NOTIFICATION_CONFIG.SLIM_LS=false`
> (results surface via each feature's own message handler, not a generic job
> notification); `post_running` sets FINISHED/FAILED. Deleting a row whose job is
> still queued/running (`ACTIVE_JOB_STATUSES`) now also terminates that job —
> `terminateActiveJobOfDeletedRun`, `node-server/src/dataset-curation/logic.ts`
> (EN-2558) — best-effort (a failed terminate still lets the delete through);
> applies to Labeling Recommendation, Synthetic Data Generation, Dataset
> Balancing, Splitting, Domain Gap, Unlabeled Analysis, and Fix Aggressor row
> deletes. Before this, deleting a still-running row's entity left its job/pod
> running with no entity to attach the result to.

### Population Exploration  *(this is a `SLIM_LS` job, NOT `ANALYZE`)*
- **Trigger:** auto-runs when the dashlet mounts. `POST /visualizations/populationExploration` then polls `POST /visualizations/getPopulationExplorationStatus` every ~3s. **Blocked only while a prerequisite Evaluate/Update-Evaluate job's `prepare_displays` step is still pending** (UserError before the job is created — only then are the scatters published and the resource pin final); once that step's event reaches `FINISHED` or `SKIPPED`, PE may run even if the evaluate job is still in progress (later steps like `visualize_samples` continue).
- **The digest** is minted server-side in one place (`calcPopulationExplorationDigest`) from the population params + `insightsRevision` + seed count + teamId; the client-passed digest is ignored (note: `sample_visualizers_revision` is **no longer** part of the digest). A new Evaluate bumps `insightsRevision` + the seed count → new digest → new scatter path → UI re-runs. (Status `NOT_FOUND` after a new eval is *expected*, not a bug.)
- **Success:** `scatter.json` present at `vis/<vis_artifact_id>/population_exploration/digest/<digest>/scatter.json` → status FINISHED; UI renders scatter dots inside the PE dashlet (no stable `id` any more — Guiding Tour ids removed, locate by topbar label).
- **UI states:** processing → "processing…" placeholder; empty → "No samples"; error → "Population Exploration creation failed" + Retry, or "Evaluate failed" when the prerequisite eval failed. (None of these states have a stable `id`/`data-testid` any more.)
- **Failure:** `NoSamplesInLS` (no LS samples match filters); stale LS indicators → "run evaluate with population exploration again".
- **No `filtered_data.csv[.zip]` in the digest folder any more** (engine #2767): the dashlet's samples download is served by the API, see [Population CSV Export](#population-csv-export--not-a-k8s-job).

### Fetch Similar
- **Trigger:** multi-select samples → **Fetch Similar** action (MUI button `label="Fetch Similar"`) → `POST /visualizations/fetchSimilar` then `getFetchSimilarStatus`. **Re-runs only if the prior status is FAILED.** Scheduled CPU (`preferCpu=true`).
- **Result is a cluster FILTER**, not a dashlet: `cluster.json` at `vis/<vis_artifact_id>/fetch_similar/<digest>/cluster.json`; the UI applies it as a fetch-similar filter and highlights matching samples in the scatter. The filter's popup shows **Samples Requested** and **Samples Fetched**, with a warning when fewer were found (web-ui #3704).
- **Failure:** `FetchSimilarNoCandidatesError` ("Fetch similar isn't possible on the entire filtered population") → FAILED. `getFetchSimilarStatus` (`node-server/src/visualizations/logic.ts`) resolves status in order: an existing `cluster.json` → FINISHED regardless of any job's recorded status; else the live `jobsDb` record for the digest (`ACTIVE_JOB_STATUSES`) wins over the k8s Job object; only then falls back to the k8s Job's mapped status (FAILED if neither exists). This replaced a k8s-Job-only lookup that could misreport while a retry was genuinely in flight — the orchestrator defers creating the k8s Job under memory pressure, and a failed k8s Job from an earlier attempt lingers for hours next to the retry. Re-runs are still gated on the prior status being FAILED (`fetchSimilar`).

### Generate Insights
- **Trigger:** Insights panel (text tab "insights", no stable `id` any more — Guiding Tour ids removed) → regenerate icon → keep-or-delete dialog (below); also auto on dashboard load + Insights Settings dialog; also the dashboard bar's **Create from filters** menu → **GENERATE FILTER FAILURE MODES** action, which opens the `GenerateFailureModesPopover.tsx` popover, on the bar's current filters. `POST /insights/generateInsights` per version. **Precondition:** the version must have an ES metrics index, else UserError "Version has no ES metric index" and no job.
- **No drill-down:** an earlier `parentInsightId` option (nest a filtered run under an existing insight) was added and then reverted — `GenerateInsightsParams`/`InsightsJobParams` (`src/insights/interfaces.ts`), the `generateInsights` validation/dispatch (`src/insights/logic.ts`), the engine request field (`SlimInsightsCalculationRequest.parent_insight_id`, `engine/src_tensorleap/contract/workerslimlsops/request/slimlsopsrequest.py`), and the `WorkerSlimLSOps.insights_calculation` arg (`workerslimlsops.py`) all no longer exist (node-server #1897 "drop parentInsightId from generateInsights", engine #2639 "stop nesting a filtered run under the analyzed insight", both EN-2549). `generateInsights` takes `projectId`/`versionId`/`filters`/`refresh`/`elementInstance`/`runName`/`mode`.
- **Keep or delete on regenerate (BF-1419):** `generateInsights` takes `mode: 'add' | 'replace'` (`InsightsGenerationMode`, `src/insights/interfaces.ts`); when set it overrides `refresh` (`replace` = `refresh: true`). `replace` hard-deletes every insight on the version's `inference_artifact_id` (`insightDb.deleteByInferenceArtifactId`) — approved and archived ones too, and those of **sibling versions sharing that inference artifact**. `add` with no filters substitutes an all-data filter (`allDataFilter()`: `dataset_state.keyword` in every split, `ALL_DATA_STATES`) and defaults `runName` to `Regenerated <YYYY-MM-DD HH:MM> UTC`, so the run lands in a section of its own instead of mixing with the current insights. `POST /insights/replaceInsightsPreview` (`{projectId, versionId}`) returns what `replace` would delete: `{insights, approved, archived, otherVersions[{id,name}]}`. In web-ui, the Insights drawer's regenerate icon and the Failure Mode Settings dialog's **Save & regenerate…** both open `RegenerateFailureModesDialog.tsx` ("Regenerate failure modes?") with **Keep & regenerate** (`add`) / **Delete & regenerate** (`replace`, disabled while the preview loads); its text reads "Deletes N failure modes, including A approved and B archived." plus the sharing versions' names. The dashboard bar's filter run sends `mode: add`. **When the version has zero failure modes to delete (EN-2629),** there is nothing to choose between, so the dialog instead shows one plain **Generate** button, title "Generate failure modes?", and sends `mode: replace` directly; the settings dialog's button reads **Save & generate** and skips the dialog entirely, calling `replaceInsightsPreview` itself to decide. MCP: `tl_run_insights` / `tl_regenerate_insights` (see `02-components.md` `/mcp`).
- **Named runs (EN-2589):** the dashboard bar's Generate failure modes popover always opens (even for a model with no instance latent space, where it used to generate immediately) so the user can optionally name the run (`MAX_RUN_NAME_LENGTH = 60`; a longer name is a UserError, `normalizeRunName` in `src/insights/logic.ts`). The name rides the job params → `InsightEntity.runName` → every insight the job produces. In the Insights panel, a named run gets its own container/section (keyed on filters **+** name, `filterSignature`/`insightRunName` in `web-ui/src/insights/filterSetUtils.ts`) labeled with the run's name instead of the numbered "Filter #N" fallback; an unnamed run still groups by filters only.
- **Outputs:** per-insight docs in mongo `insights` (status `InReview`, stamped with `insightsCounter`); `versions.resources.csv_blob_path` + `vis_resources.insights_revision`; bumps `populationExplorationDigestSeedCount` once (→ one pop-exp re-run). Engine uploads the insights CSV to the bucket; reads `es_metrics_index`.
- **Status management (not a job):** `POST /insights/applyInsightsStatus` (`applyInsightsStatus` in `logic.ts`) now takes `insightIds: string[]` (was a single `insightId`) and batch-updates mongo `insights` via `insightDb.updateStatus({cids, ...})` (was `updateOne`/`cid`) — multi-select approve/archive in the Insights panel, not a job-spawning action.
- **Success:** job FINISHED + `insights` docs at the current `insightsCounter` + `.insight-card` (className, not an id) cards in the insights list + `csv_blob_path` populated.
- **Failure / gotchas:** SLIM pod OOM (insights load latent spaces in one pod, no scaling) → FAILED; **empty insights list → FINISHED with no cards** (often mistaken for failure); revision mismatch → UI shows wrong-revision/empty list. A Phase 0b (non-low-perf insights on the default LS) exception no longer fails silently nor claims "no insights" — the job still FINISHES (Phase 1 low-perf insights are independent) but now logs the traceback and sends a UI warning "Some insights could not be computed for this run" (`InsightsCalculationManager._send_warning`, `engine/src_tensorleap/trainer/insights_calculation_manager.py`). A `refresh`/`replace` regenerate's delete of the prior insights (`insightDb.deleteByInferenceArtifactId`) now runs only after every precondition check passes, right before the job is published (`generateInsights`, `node-server/src/insights/logic.ts`) — a rejected request (e.g. "Version has no ES metric index") leaves the current insights untouched instead of wiping them first.
- **Out-of-Distribution insights are hidden from this panel and its summary** (`InsightsListPanel.tsx`/`InsightSummary.tsx` filter out `ScatterInsightType.OutOfDistribution`) — the `insights` docs still exist, but OOD surfaces only via the Unlabeled Analysis top panel's drill-down (see below).

### Dataset Balancing  ·  Synthetic Data Generation  ·  Labeling Recommendation (DS Curation)
All are launched from the **DS Curation** toolbar button → `DatasetCurationDialog`
(title "DATASET CURATION LIST"), now six tabs: **LABEL NEXT** (default, tab *value*
`UNLABELED`) **/ UNLABELED** (tab *value* `UNLABELED_ANALYSIS`, see the Unlabeled
Analysis section below) **/ DOMAIN GAP / SYNTHETIC / PRUNING / SPLITTING**, via
`EvaluationAwareActionButton` (warns if the eval is incomplete). Splitting and Domain
Gap are covered in their own sections. ⚠️ The tab **labels** were reshuffled when
Unlabeled Analysis was added — the pre-existing tab (value `UNLABELED`, backs Labeling
Recommendation, component `UnlabeledTabContent.tsx`) is now labeled "LABEL NEXT", and
the label "UNLABELED" moved to the brand-new tab (value `UNLABELED_ANALYSIS`, component
`UnlabeledAnalysisTabContent.tsx`). Don't confuse the tab *value* with its *label*.

| | Dataset Balancing | Synthetic Data Generation | Labeling Recommendation |
|---|---|---|---|
| endpoint | `/datasetcuration/generateDatasetBalancing` | `/datasetcuration/generateSyntheticData` | `/datasetcuration/generateLabels` |
| `slim_request_type` | `dataset_balancing` (algo PRUNING) | `synthetic_calibration` | `labeling_recommendation` (algo CORESET, or **MaxHerding** while training+requested labels stay under 500 — `maxherding.MAX_LABELED`, `engine/src_tensorleap/trainer/ds_curation/maxherding.py`) |
| mongo entity | `datasetbalancing` | `syntheticdata` | `generatedLabels` |
| bucket output | `digest_<d>/dataset_balancing/{dataset_balancing-recommendations.csv[.tar.gz], dataset_balancing_cluster_filter.json, dataset_balancing_stats.json}` (node-server exposes the stats file as `statsFileUrl`) | `digest_<d>/synthetic-calibration/{next_trials.csv, best_trials.csv}` + `synthetic_top_panel.json` (both manual and auto flows write this; node-server exposes it as `statsFileUrl`) | `digest_<d>/labeling/{labeling-recommendations.csv, labeling_cluster_filter.json, labeling_stats.json, suggested_cluster.json}` |
| UI tab | PRUNING | SYNTHETIC | LABEL NEXT (tab value `UNLABELED`) |
| validation block | no model / no dashboard / no pop-exp dashlet | "Target is empty" / "No sources added" | "No model selected" |

- **Success (all):** job FINISHED + entity row present + the output file(s) exist in
  the bucket + a new row in the tab's DataGridPro. **Note:** a job can be FINISHED
  while the output file is absent (e.g. optimizer produced no trials) → the UI row
  shows no download. Don't treat FINISHED alone as success — check the bucket file.
- **Labeling Recommendation from MCP (BF-1419):** `tl_label_next` calls the same
  `generateLabels` (now returns the job id) with `count`/`filters`/`latentSpace`/
  `instances`; refused on Free Tier (`licenseLimitError`); an identical in-flight run
  is returned instead of a second job. `tl_get_label_next` reads the picks. The run
  shows as a normal LABEL NEXT-tab row.
- **Labeling Recommendation → "Apply as dashboard top panel":** each LABEL NEXT-tab
  row can mint a dashboard top panel from its `suggestedClusterFileUrl` (needs
  `statsFileUrl` too) via `applyUnlabeledTopPanel` (web-ui `UnlabeledTabContent.tsx`).
  While that panel is open, the Population Exploration dashlet no longer just
  filters down to the suggested samples — it swaps its cluster filter to the
  recommendation's balanced/`filterFileUrl` blob so the dashlet keeps showing the
  labeled, suggested, and not-chosen populations together (`useLabelingPopulationClusterSwap`
  in `web-ui/src/dashboard/top-panel/useTopPanelState.ts`); every other dashlet is
  still filtered to just the suggested samples.
- **Dataset Balancing → "Apply as dashboard top panel":** same pattern on the
  PRUNING tab — a row with both `statsFileUrl` and `filterFileUrl` shows an
  "Apply as dashboard top panel" action (`handleApplyTopPanelClick` in web-ui
  `BalancingTabContent.tsx`) that mounts a 4th top-panel kind (`kind: 'pruning'`,
  `applyPruningTopPanel` in `DashboardContext.tsx`) rendering the coverage curve
  / kept-vs-pruned metadata distribution from the stats blob
  (`PruningTopPanel.tsx`), replaces the dashboard's global filters with the
  run's training-split cluster filter, and joins the run's version to the
  dashboard's selection — same one-batched-write shape as `applyDomainGapTopPanel`.
  **No longer dormant:** engine now writes `dataset_balancing_stats.json`
  (`DatasetBalancing.upload_balancing_stats`, `engine/src_tensorleap/trainer/ds_curation/dataset_balancing.py`)
  and `@tensorleap/api-client`/`@tensorleap/engine-contract` were regenerated with
  `statsFileUrl`/`DatasetBalancingStats` — the web-ui's hand-mirrored
  `DatasetBalancingRecord`/`DatasetBalancingStats` shim types (former
  `datasetBalancingTypes.ts`) were deleted in favor of the real generated types,
  so PRUNING rows now get the richer action once the job has finished.
- **Synthetic Data Generation → "Apply as dashboard top panel":** same pattern on
  the SYNTHETIC tab — a row with both `filterFileUrl` and `statsFileUrl` (cast as
  `SyntheticDataWithStats` in web-ui, since `@tensorleap/api-client` hasn't
  regenerated the field yet) shows an "Apply as dashboard top panel" action
  (`handleApplyTopPanelClick` in web-ui `SyntheticTabContent.tsx`) instead of the
  older "Apply filter to Population Exploration" button; a row with only
  `filterFileUrl` still gets the older button. Applying mounts a 5th top-panel
  kind (`kind: 'synthetic'`, `applySyntheticTopPanel` in `DashboardContext.tsx`,
  gated by `useTopPanelSyntheticRecord` in `useTopPanelState.ts`) rendering the
  MMD-convergence trial curve / simulation mix / recipe params from the
  `synthetic_top_panel.json` stats blob (`SyntheticTopPanel.tsx`), replaces the
  dashboard's global filters with the job's real-vs-synthetic cluster filter, and
  joins the job's version to the dashboard's selection — same
  one-batched-write shape as `applyDomainGapTopPanel`. Switching version/filters
  is confirmed first if it would drop existing dashboard state.
- **⚠️ Synthetic confusion:** the SYNTHETIC tab now has **two modes**, both labeled
  `subType='Synthetic Data Generation'` (same k8s job name, same `syntheticdata`
  mongo collection):
  - **Manual** → `POST /datasetcuration/generateSyntheticData` → **`SLIM_LS`**
    calibration/optimizer job (single SLIM pod, `slim_request_type=synthetic_calibration`,
    `preferCpu=true`).
  - **Auto** → `POST /datasetcuration/generateAutoSyntheticData` → engine
    **`SYNTHETIC`** job (`WorkerSyntheticJob`, `SyntheticJobRequest` with
    `simulation_names`/`target_filters`/`initial_simulation_filters`; the engine
    generates simulation parameters itself, so `simulations_data` is sent empty) —
    this one **does** spawn redis+generic+streaming.
  Tell them apart by the pod signature / `jobType` label, not the subType.
- **Auto mode can now resume a killed job instead of restarting from scratch:**
  `POST /datasetcuration/continueAutoSyntheticData {projectId, jobId}` (node-server
  `continueAutoSyntheticData`, `logic.ts`) re-submits the predecessor's params with
  `previous_synthetic_job_ids`/`continued_from_job_uid` set (`syntheticLineage`) so the
  new `SYNTHETIC` job's request carries the continuation handshake. Engine-side
  (`WorkerSyntheticJob._run_synthetic`, `workersynthetic.py`) loads the latest
  `CheckpointStore` entry for the digest and, if its `lineage_job_uid` is in this job's
  lineage **and** `model_id`/`epoch`/schema/simulations all match the current request,
  fast-path-resumes from the checkpoint's stage (skipping calibration entirely when the
  predecessor had already reached persisting) instead of recalibrating from scratch; any
  mismatch is logged as a warning and falls back to a fresh run. This resolves a
  previously-open gap: the checkpoint/journal writer existed with no call site before.

> **Run warnings and user errors (BF-1475):** Label Next warns when fewer
> unlabeled samples exist than requested (and suggests all of them); Pruning warns
> about metadata names that don't exist in the version, and fails with a readable
> reason when its filters leave fewer than 3 training samples.

### Splitting (resplitting)
The 7th of 9 `SLIM_LS` request types: `slim_request_type=resplitting`, worker
`WorkerSlimLSOps.resplitting`. It re-splits the dataset across train/val/test:
groups samples by `keep_together_metadata`, stratifies across `split_across_metadata`
(whole groups placed so each value follows the target ratios overall and per
cluster, `_assign_splits_stratified`; a UI warning when a value's share in a split
is more than 10 points off its overall share)
(request `SlimResplittingRequest`, subsets mapped to the engine's numeric
`DataStateEnum` training=0/validation=1/test=2).
- **Trigger:** DS Curation → **SPLITTING** tab → `POST /datasetcuration/generateDatasetSplitting`
  `{projectId, versionId, splitsToResplit, keepTogetherMetadata, splitAcrossMetadata}`;
  `subType='Splitting'`, `preferCpu=true`. UI validation: "No model selected".
- **Spawns:** a single `SLIM` pod (no redis/generic/streaming), like the other SLIM_LS jobs; k8s job `splitting-<jobId>`.
- **Outputs:** mongo `datasetsplitting` entity (now tracking `hasStatsFile`); bucket `digest_<d>/resplitting/{<jobUid>.csv, resplitting_cluster_filter.json, resplitting_stats.json}` — the CSV is named `<jobUid>.csv` by the engine (uid = job.cid), only the filter/stats filenames are fixed (`Resplitting.upload_resplitting_stats`, `engine/src_tensorleap/trainer/ds_curation/resplitting.py`; `RESPLITTING_STATS_FILENAME`, `node-server/src/utils/storage.ts`).
- **Success:** job FINISHED + a new row in the SPLITTING tab's DataGridPro.
- **Apply as dashboard top panel:** same pattern as Dataset Balancing — a row
  with both `statsFileUrl` and `filterFileUrl` shows an "Apply as dashboard top
  panel" action (`handleApplyTopPanelClick` in web-ui `SplittingTabContent.tsx`)
  that mounts a 6th top-panel kind (`kind: 'resplitting'`,
  `applyResplittingTopPanel`/`useTopPanelResplittingRecord` in
  `DashboardContext.tsx`/`useTopPanelState.ts`) rendering the split-movement
  matrix / before-vs-after split sizes / domain-gap and metadata-coverage
  distributions from the stats blob (`ResplittingTopPanel.tsx`), replaces the
  dashboard's global filters with the run's resplit-samples cluster filter, and
  joins the run's version to the dashboard's selection — same
  one-batched-write shape as `applyDomainGapTopPanel`/`applyPruningTopPanel`.

### Unlabeled Analysis  *(new SLIM_LS subtype)*
The 8th of 9 `SLIM_LS` request types: `slim_request_type=unlabeled_analysis`
(`SlimRequestTypeEnum.unlabeled_analysis`, `engine/src_tensorleap/contract/workerslimlsops/request/slimlsopsrequest.py`),
dispatched to `WorkerSlimLSOps.unlabeled_analysis_task` → `UnlabeledAnalysis.run_unlabeled_analysis`
(`engine/src_tensorleap/workers/workerslimlsops/workerslimlsops.py`,
`engine/src_tensorleap/trainer/ds_curation/unlabeled_analysis.py`). It triages a filtered unlabeled
population against three questions: out-of-distribution clusters, similarity to known
low-performance "aggressor" clusters, and a per-sample trust/confidence score
(`engine/src_tensorleap/contract/workerslimlsops/response/unlabeledanalysisstats.py`).
- **Trigger:** DS Curation dialog's **UNLABELED** tab (tab *value* `UNLABELED_ANALYSIS`, distinct
  from the older `UNLABELED` tab which is now labeled "LABEL NEXT" and still backs Labeling
  Recommendation) → `POST /datasetcuration/generateUnlabeledAnalysis` `{projectId, versionId,
  filters?, latentSpaceType?, elementInstance?}` (`node-server/src/dataset-curation/controller.ts`,
  `logic.ts: generateUnlabeledAnalysis`); `subType='Unlabeled Analysis'`, `preferCpu=true`. The
  request also carries `aggressors` (the version's current low-performance insight refs, via
  `getAggressorRefs`) and `insights_counter` pinned to the live revision.
- **Spawns:** a single `SLIM` pod (no redis/generic/streaming), like the other SLIM_LS jobs; k8s job `unlabeled-analysis-<jobId>`.
- **Outputs:** mongo `unlabeledanalysis` entity (`node-server/src/dataset-curation/db.ts`, collection
  `unlabeledanalysis`) tracking `hasStatsFile`; bucket `stats.json` written by
  `UnlabeledAnalysisStore` under `vis/<vis_artifact_id>/unlabeled_analysis/<analysis_id>/`, where
  `analysis_id` is the job id — unlike Dataset Balancing/Splitting/Labeling this is **not** keyed by
  `digest_<d>` (it mirrors `DomainGapStore`'s per-run, version-coupled directory instead). Per-sample
  OOD/trust results are written separately as display metadata (for the Population Exploration
  scatter), not into `stats.json`. On an element-instance project, an image-level run leaves instance
  rows out of `total_unlabeled_size`, so it counts images (`_total_unlabeled_size`).
- **Success:** job FINISHED + `stats.json` present (`hasStatsFile=true`) + a new row in the UNLABELED
  tab's DataGridPro.
- **Apply as dashboard top panel:** a row can mint a top panel via `applyUnlabeledAnalysisTopPanel`
  (`web-ui/src/dashboard/DashboardContext.tsx`), gated by `useTopPanelUnlabeledAnalysisRecord`
  (`web-ui/src/dashboard/top-panel/useTopPanelState.ts`) and rendered by
  `web-ui/src/dashboard/top-panel/UnlabeledAnalysisTopPanel.tsx` — same one-panel-at-a-time pattern
  as Domain Gap/Pruning's top panels. Uses icon `web-ui/src/ui/icons/ood-cluster-icon.svg`. An OOD
  card's drill-down (`OodDrillDown`/`DrillDownCard`) includes a **Correlated Metadata** section
  (`DrillDownCorrelatedMetadata`, shared row-building via `correlatedRows` with
  `GenericInsightTopPanel.tsx`) ranking the cluster's metadata by mutual information, unique-value
  chips first.
- **Note:** `WorkerSlimLSOps._unlabeled_analysis_request` (`workerslimlsops.py`) still contains a
  fallback path that re-tags a `synthetic_calibration`-shaped request as `unlabeled_analysis`,
  described in its docstring as a transitional shim from "before node knows how to send
  `unlabeled_analysis`". node-server's `generateUnlabeledAnalysis` (`logic.ts`) already sends the
  real `slimRequestType: 'unlabeled_analysis'`, so that fallback should be dead in practice — worth
  a live-cluster spot-check if this job ever appears to run with an empty/wrong request shape.

### Fix Aggressor (manual insight)  *(new SLIM_LS subtype)*
The 9th `SLIM_LS` request type: `slim_request_type=manual_insight`
(`SlimRequestTypeEnum.manual_insight`, `engine/src_tensorleap/contract/workerslimlsops/request/slimlsopsrequest.py`),
dispatched to `WorkerSlimLSOps.manual_insight` (`workerslimlsops.py`), which calls
`InsightsCalculationManager.calculate_manual_insight` → `save_manual_insight`
(`engine/src_tensorleap/trainer/insights_calculation_manager.py`). It builds a low-performance
insight from a **user-picked** set of samples instead of an automatically-discovered failure
cluster: the labeled (training/validation/test) samples matching `es_filters` become the
insight's core, then it runs through the same extend/severity/metrics/automatic-test/MI/top-panel/
aggressor-fixing pipeline as an automatic insight (no sub-insights, never published).
- **Recommended samples may be re-picked (automatic and manual insights):** flag
  `FIXING_DIVERSITY` (on by default) replaces redundant top picks (near-copies)
  with ones that cover the insight's validation/test members
  (`engine/src_tensorleap/trainer/aggressor_fixing/diversity.py`). The number of
  recommended units is unchanged; redundancy below `GATE_ON` leaves the list as
  is. The outcome (`changed`, `reason`) is under `diversity` in the extras saved
  with the insight's aggressor-fixing blob; a change also logs
  `diversity re-picked the … recommended units`.
- **Trigger:** Sample Collections drawer → a collection's **Fix Aggressor** action
  (`handleFixAggressor` in `web-ui/src/sample-collection/CollectionsDrawerContent.tsx`) opens the
  DS Curation dialog on its **MANUAL_INSIGHT** tab (`ManualInsightTabContent.tsx`), prefilled with
  the collection's filter and a candidate version (`isManualInsightVersion` — the version must have
  a `modelId`); submitting → `POST /datasetcuration/generateManualInsight`
  `{projectId, versionId, filters}` (`node-server/src/dataset-curation/controller.ts`,
  `logic.ts: generateManualInsight`) — UserError "Fix Aggressor requires at least one filter" if
  `filters` is empty. `type='SLIM_LS'`, `subType='Fix Aggressor'`, `preferCpu=true`.
- **Spawns:** a single `SLIM` pod (no redis/generic/streaming), like the other SLIM_LS jobs; k8s job `fix-aggressor-<jobId>`.
- **Outputs:** mongo `manualinsights` entity (`node-server/src/dataset-curation/db.ts`,
  `MANUAL_INSIGHT_COLLECTION`) tracking the job ref; bucket
  `digest_<d>/manual_insights/<jobId>.json` — a `LowPerformanceInsight` JSON written by
  `BaseStorage.get_manual_insight_path(job_uid)` (engine `basestorage.py`), `job_uid` = job cid, same
  `digest_<d>` pattern as Dataset Balancing/Labeling/Splitting.
- **Success:** job FINISHED + a row in the MANUAL_INSIGHT tab's run list
  (`getManualInsights`/`ManualInsightRun`).
- **Note:** the contract (`SlimManualInsightRequest`) carries an optional `latent_space_type`
  (friendly manifest name, stored id, or pre-#2447 `user_custom` name, resolved via the same
  `resolve_requested_ls_name` helper used elsewhere for custom-LS name compatibility —
  `engine/src_tensorleap/enginevisualizer/latent_space_manager.py`), but node-server's
  `generateManualInsight`/`GenerateManualInsightParams` never populates it today — in practice a
  Fix Aggressor insight always resolves to the **base** latent space.

---

## PUSH and its phases

### Push  (`PUSH` / `WorkerPush`)
- **Trigger:** primarily the **`leap push`** CLI (also code-integration panel). `POST /versions/push` (new version + model upload) or `POST /versions/pushOverride` (re-push to an existing version, reuses model). Web-ui renders **status only** — there is no primary push button in the SPA. CLI note: passing `-n/--name` with no `--overwrite` target now signals intent to create a **new** version and skips the interactive overwrite prompt (`wantsNewVersion` in `leap-cli/cmd/root_cmd/push.go`); it still prompts for `--model-path` if omitted.
- **Spawns:** redis + generic-process(1, priorityClass `low-medium-priority`), **no** streaming-handler.
- **Phases inside the one job:** Code Parse (`CodeParser.parse()`) → Import Model (`ImportModel.import_and_validate()`) → Graph Validate (`ValidateAssets`). Job events: `dataset_parse → load_data → parsing_model → convert_to_tensorleap_format → (build/run/testing) `.
- **Outputs:** mongo `codesnapshots` (`testStatus` = `testSuccess`/`testFail`, parseResult/setup/modelSetup), `versions` (`modelHash`, `modelId` — **not** `data`), `models`; the model graph itself is written by the engine straight to blob storage at `<versionDir>/model_graph.json` (`engine/src_tensorleap/workers/workerpush/importmodel.py`, node-server `readModelGraph`/`modelGraphBlobPath` in `src/model-graphs/store.ts`) and node-server verifies the blob exists before stamping `modelHash`; bucket uploaded model + weights `.onnx` (`BaseStorage.get_current_weights_path`, `engine/src_tensorleap/utils/leapstortage/basestorage.py` — was `.h5` pre-ONNX-cutover) + `graph_assets-<uuid>.json` + engine file contract.
- **Success:** job FINISHED; `codesnapshot.testStatus='testSuccess'`; version has `modelHash` set + a `model_graph.json` blob in storage; `graph_validator` published with no error; Version Control state → **PUSHED** ("Pushed", with a Run-evaluate action).
- **Failure (CLI surfaces a ValidateAsset report):** Code Parse `is_valid=false` → "Dataset parse failed" (import skipped); **non-ONNX `--type` (`JSON_TF2`/`PB_TF2`/`H5_TF2`) now fails every push** with "Only ONNX models are supported. Export your model to ONNX and push again." (`ONLY_ONNX_MODELS_MESSAGE`, `InvalidModelArtifact`, raised in `_import_model` before any upload — `engine/src_tensorleap/workers/workerpush/importmodel.py`) — the engine's TF/Keras stack was replaced by `onnxruntime` and only `ImportModelTypeEnum.ONNX` is accepted, even though the CLI flag/contract still list the other types; graph validation errors → push fails (`PUSH_FAILED`); pod OOM/crash → `codesnapshot.testStatus='testFail'`, job FAILED.
- **Pre-ONNX-cutover versions (Evaluate/Analyze/Export, not Push):** a version pushed by the old TF engine has only Keras `weights.h5`, no `weights.onnx`. The engine no longer looks for the `.h5` (the dedicated "pushed before the ONNX engine" message was removed, engine #2779): loading the model raises `Weights file not exist` (`OnnxLeapModel.load_weights`, `engine/src_tensorleap/leapmodel/onnx_leap_model.py`), and Export fails with "Export model has failed: the version has no ONNX model, re-push it" (`utils/export_model/onnx_model_exporter.py`). The fix is to re-push the model as ONNX, not retry the job.
- **Free Tier git-origin lock (pre-job, 403):** the CLI sends the pushing repo's `git remote get-url origin` (`code.GitOriginURL` in `leap-cli/cmd/root_cmd/push.go`) as `gitOrigin` on the push request; node-server's `assertPushOriginAllowed` (`src/license/policy.ts`, called from `src/codeSnapshots/logic.ts`) links a Free Tier project to the first origin it sees a version from, and rejects a push from a **different** origin with `403 LICENSE_LIMIT` ("Pushing from another git repository…") before any job is created — no pod, no `codesnapshots` doc. Pushes without a detectable origin (e.g. not a git repo) are never gated. Not Free Tier → no-op. This is the **only** way a Push can be license-blocked: `'Push'` is in `NO_LICENSE_OPEN_JOB_SUBTYPES` (`src/license/policy.ts`), so `assertJobAllowedByLicense`'s no-license/expired-license check (`assertHasLicense`) never fires for it — a Push always goes through and writes its version even with no active license.
- **No active license → CLI auto-skips `--eval` instead of being blocked:** before pushing, `leap push` now asks the server's `GetEnvironmentInfo` for `noActiveLicense` (`auth.NoActiveLicense`, `leap-cli/pkg/auth/license.go`) and, if true, turns off `runEval` for this push (`pushState.skipEvalWithoutLicense`, `leap-cli/cmd/root_cmd/push.go`) — no evaluate-trigger prompt, no `PlanEvaluatesNewSamples` auto-opt-in — and prints a warning ("push will go through, but no evaluation will start…"/"no evaluation was started…") instead of the old server-side block. A server that can't be reached for env-info is treated as licensed (fails open to whatever the license actually allows).
- **Draft, in-progress ("False-Positive Instances"):** a user's code-loader integration may define `tensorleap_false_positive_instances_encoder` (and a custom-latent-space counterpart); `WorkerPush._check_fp_encoder_allowed` (`engine/src_tensorleap/workers/workerpush/workerpush.py`) fails the push if that decorator is present but the installation's `INSTANCE_LS_FROM_PARENT` feature flag is off. No new job subtype, API route, mongo collection, or UI exists for this yet — it only adds extra model-predicted instance samples to the same Evaluate run, dispatched through the existing generic-worker RPCs (`has_false_positive_instances`/`get_false_positive_instances`/etc., `workergenericprocessor/scriptcommandrunner.py`). Still below this doc's tracking granularity; watch for a node-server/web-ui surface landing.

### Code Parse (`DATASET_PARSE`) and Import Model (`IMPORT_MODEL`)
These remain `JobTypeEnum` values + notification configs, but in the unified flow
they run as **phases inside the PUSH pod** (no standalone job/manager branch). Their
observables are the engine messages `source='dataset_parse'` and `source='import_model'`
consumed by node-server, and the mongo writes listed above. The Code Parse result
renders in the **code-integration panel** (no stable container `id` any more —
Guiding Tour ids removed; the panel's expand control has `data-testid="expand-node-details"`,
`web-ui/src/layer-details/CodeIntegration.tsx`); the imported model graph renders
in the version's network/graph view.

---

## Graph jobs (two distinct things)

> The recon found the two graph jobs slightly conflated across sources. Treat this
> section as "verify on a live cluster" if precise behavior matters for a test.

### Graph Validate — `DRY_RUN_GRAPH` / `WorkerGraphValidator`
- Runs the graph on `/cpu:0`; **spawns** redis + generic-process(1) (`hasWorker=true`).
- Emitted as the `graph_validator` phase during Push/import; result persisted to
  `versions.graphValidationData` (`updateGraphValidation`). Node marks the job FAILED
  if any node has an error.
- **UI:** network-editor per-node validation markers (`web-ui/src/network-editor/graph-calculation/GraphValidate.ts`) + a general-error banner; in the push flow, validation errors fail the push and a notification "Graph validation found N issue(s): …" appears.
- **Failure:** `MissingInputTensorException`, "Dataset Error: …", or any visualizer/loss/metric node error → `graph_has_error` → FAILED.

### Graph analyze — `ANALYZE_GRAPH` (engine worker removed)
- **Engine-side worker deleted.** The TF/Keras→ONNX cutover (`engine/src_tensorleap/manager/manager.py`) removed both the `workergraphanalyzer` module and its `JobTypeEnum.ANALYZE_GRAPH` dispatch branch; the engine now hits the `else` clause and raises `ValueError('Unsupported job_type')` for this type, with no compensating worker registered. The `ANALYZE_GRAPH` contract enum value itself stays (removing it cross-repo is a separate change) — it was previously static analysis (per-node output shapes/dtypes, no sample inference), spawning nothing beyond the engine main pod, not persisted in node-server (routed to an `unsupportedGraphAnalyzerHandler` and pushed straight to the web-ui network-editor; no notification, `ANALYZE_GRAPH` notify=false).
- **Open gap:** could not confirm from source whether node-server/web-ui still actively triggers this job type in the current product (no live call site found in `node-server/src/jobs` or `web-ui/src/network-editor` beyond the notify-flag map and Storybook fixtures) — a human should verify whether this is a live regression or an already-dormant code path.

---

## Streaming Samples Vis (`STREAMING_SAMPLES_VIS`)
- **Trigger:** auto (`createStreamingSamplesVisJob`, `trigger='Auto'`, `preferCpu=true`), deduped against a live k8s job **of the same user** (one job and queue per user, BF-1480). Per-sample requests are pushed to RabbitMQ queue `<visArtifactId>-<userId>-streaming-samples-visualizations`; node-server and engine must both build that name, so a version mismatch between them leaves the grid waiting.
- **Spawns:** redis + generic-process(1), **no** streaming-handler, no autoscaler; the main pod is pinned tiny (1Gi / 100–500m).
- **No persistence:** visualized items are computed **in memory** and pushed to the UI as `source='streaming-samples'`. The job ends on subscriber timeout.
- **UI consumer:** backs the **collection sample-viewer grid** — the grid requests per-viewport visualizations via `generateStreamingSamplesVis` (debounced on scroll-stop, deduped against an in-memory FIFO cache) and receives them as `source='streaming-samples'` socket pushes. End-to-end: [Flow C in 03](03-data-flows.md#flow-c--collection-sample-viewer-grid).
- **⚠️ vs Visualizers Calculation:** Streaming Samples Vis runs ONE visualizer on demand for an explicit `sample_identities` list, in-memory, single generic-process, no persistence. Visualizers Calculation is a *batch* job that scales generic-process replicas + streaming-handler + autoscaler and **persists** results.
- **Failure (per-sample, has_error):** "Unknown visualizer"; "Sample X does not exist in this session run" (stale `visArtifactId` from a different run); "Visualization error: …".

---

## Samples CSV Export  *(new — not a k8s job)*
A request/response HTTP export, not a job: no `jobId`, no k8s object, nothing
in the `jobs` mongo collection. Covered here because it shares the collection
sample-viewer grid surface with Streaming Samples Vis above.
- **Trigger:** `CollectionMetadataTable`'s download button → `POST
  /sample-collection/exportSamplesCsv` (node-server `src/sampleCollections/
  controller.ts` → `csvExport.ts: exportSamplesCsv`) with the table's current
  `columns`/`sort`/`filters` and either `versionId` or
  `collectionId`+`inferenceArtifactId`. A view that already fits in one grid
  page (≤ `TABLE_PAGE_SIZE`/500 rows, `useCollectionSamplePage.ts`) is instead
  exported client-side via DataGrid's own `exportDataAsCsv` — the server is
  only asked for views bigger than the loaded page.
- **What it does:** opens an Elasticsearch point-in-time, scans with
  `search_after` (no `from`/`size` window limit), and streams the CSV back
  page by page (`scanSampleRows`/`exportSamplesCsv`,
  `node-server/src/sampleCollections/csvExport.ts`). No persistence — the
  response **is** the file.
- **Limits (config key `samplesCsvExport`, `node-server/src/config.ts`):** row
  cap `maxRows` (env `SAMPLES_CSV_EXPORT_MAX_ROWS`, default 250,000) — a
  bigger view is refused with **HTTP 413** (`CSV_EXPORT_TOO_MANY_ROWS`) unless
  the client passes `maxRows` to export just the view's first rows in sort
  order; concurrency cap `maxConcurrent` (env
  `SAMPLES_CSV_EXPORT_MAX_CONCURRENT`, default 2) per server — a further
  concurrent export gets **HTTP 429** (`CSV_EXPORT_BUSY`).
- **Success:** HTTP 200, `text/csv` stream, `Content-Disposition` attachment;
  web-ui's download manager shows progress (`samplesCsvExportApi.ts`).
- **Failure/gotchas:** client disconnect mid-stream destroys the scan and
  closes the point-in-time (no orphaned PIT); a page error ends the response
  as a stream error, not a silently-truncated file; 413/429 surface in the
  download panel, not as a file.
- **Stored CSV variant (`/stored-csv`, `node-server/src/storedCsv/`):** for CSVs
  an engine job already wrote to project storage (e.g. insights/balancing/
  splitting outputs). `getStoredCsvColumns` lists a file's columns + defaults;
  `exportStoredCsv` streams it keeping only the chosen `columns` (path must be
  `.csv`, `.csv.zip` or `.csv.tar.gz` inside the project, else `UserError`).
  It acquires the same `acquireExportSlot` as the samples export (same 429).

---

## Population CSV Export  *(not a k8s job)*
- **Trigger:** Population Exploration dashlet **Download Samples** (`DownloadAllSamplesButton.tsx`;
  with several versions selected, pick one) → `POST
  /sample-collection/getPopulationCsvColumns` → column picker → `POST
  /sample-collection/exportPopulationCsv` (node-server
  `src/sampleCollections/populationCsv.ts`). Needs no finished PE job or bucket file.
- **Rows:** every sample of the version matching the dashlet and global filters
  in the current image/instance mode, limited to those the shown latent space
  covers. Not the scatter's `numOfSamples` subset. No row cap (no 413), rows in
  index order.
- **Limits:** shares the `samplesCsvExport` page size and concurrency slots with
  the samples export (429 when busy).
- **Success:** `text/csv` attachment; the UI names it
  `filtered_data_<versionName>.csv`; booleans are written `True`/`False`.
- **Failure:** 404 when nothing matches or the latent space has no stored
  samples; an unknown or empty column list is a `UserError`. A failure to read
  the columns shows as a snackbar error.

---

## Warmup (`WARMUP`)
- **Trigger:** `useServerWarmup` calls `POST /jobs/warmup` on user activity, throttled once/10min; gated by the `WARMUP` engine setting, whose **default** is now install-configurable: `node-server/src/config.ts`'s `engineWarmupDefault` reads env `ENGINE_WARMUP_DEFAULT` (convict default `true`) and seeds the setting's default in `src/settings/config-settings/engine-settings.ts`. The `tensorleap` chart sets `ENGINE_WARMUP_DEFAULT: "false"` for on-prem/local installs (`node-server-env-configmap.yaml`), so on-prem defaults Warmup **off**; cloud/SaaS installs (no env override) still default it **on**. A team can always override the setting explicitly regardless of this default.
- **What it actually is:** a k8s **placeholder Job** `engine-warmup-<teamId>-<machineTypeId>` with `WARMUP_MAX_JOBS` parallel pods that each request `nvidia.com/gpu:1` at `warmup-priority` and just `sleep $WARMUP_TIMEOUT_SEC`. Its purpose is to **reserve/keep GPU node capacity warm** (prevent autoscaler scale-down, pre-pull the engine image). The engine `manager.run` `WARMUP` branch is a no-op that only logs "Engine is up and warm".
- **Observe** the `warmup-job=true,created-by=node-server` Job, **not** an engine worker. No UI surface, no persisted status. Success = pods Running then `.status.succeeded`, and subsequent real jobs schedule without cold-start delay.

---

## Project jobs — REMOVED

Export/Copy/Import Project (node jobs `EXPORT_PROJECT`/`IMPORT_PROJECT`, the in-pod
node-server runner, the Hub gallery, and the Download/Upload/Export project dialogs)
were deleted entirely: `node-server` #1870 ("Remove project import, export and
download") dropped the `exportProject`/`importProject`/`downloadProject`/
`uploadProject`/`getLatestExportedProject` endpoints, the `EXPORT_PROJECT`/
`IMPORT_PROJECT` `JobType`/`JobSubType` values, and the node-job runner
(`src/node-jobs/job.ts`); `web-ui` #3502 ("Remove project upload, download and
export UI") dropped `DownloadExportProjectDialog`/`UploadProjectDialog` and the
Importing row state. `node-job-template-cm` is retained for an unrelated job
(`migrate-sessions-to-versions`) — its presence is not evidence this feature is
still alive. See [02-components.md](02-components.md) and
[04-job-types-and-lifecycle.md](04-job-types-and-lifecycle.md) for more.

---

## engine-orchestrator (always-on, not a per-request job)
The static `engine-orchestrator` Deployment (`python -m src_tensorleap.engine.engine_scheduler`,
SA `deployment-manager`, container `orchestrator`, `app=engine`). Loop: monitor
failed jobs/pods, report `active_jobs_report` + `failure_jobs_report` to node-server,
scale generic-process Deployments, clean orphan `jobId`-labeled resources, emit
starvation (pod Pending >300s) and memory-leak (20 consecutive RAM increases)
warnings. **If it's down:** TRAINING/ANALYZE throughput stalls (no autoscale),
orphan pods accumulate, OOM/ImagePull failures are never surfaced (jobs look hung).
Logs: "Starting engine scheduler service…", "Monitoring failed jobs", "scaled
generic-process deployment", "deleting orphan per-job resource".
