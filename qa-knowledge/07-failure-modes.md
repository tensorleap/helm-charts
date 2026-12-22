# 07 · Failure-mode playbook

Symptom → root cause → the exact signal that confirms it. Organized by where the
failure surfaces. Use this to **classify** a failure, not just report "it broke".

> General principle: a job has **no retries** (`backoffLimit=0`). A pod that dies
> is final; the orchestrator reconciles status. Always correlate three views:
> Mongo `jobs.status`, `kubectl get pods -l jobId=<jobId>`, and the relevant pod
> logs.

---

## A. Auth / transport (no job is created yet)

| Symptom | Root cause | Confirm |
|---|---|---|
| Login never completes; `AuthLoadingScreen` (`role=status`) never clears; repeated `GET /auth/realms/.../auth` | Keycloak `check-sso` failing: clock skew, wrong realm URL, blocked cookies; on non-localhost plain HTTP the Web-Crypto polyfill must be active or PKCE S256 fails | browser console `Error initializing auth`; no token lands; check Keycloak pod logs + realm config |
| Every `/api/v2` returns **401 "No token provided"** with an `Authorization` header present | harness/client used `Bearer` instead of **`KBearer`** | inspect the request header scheme; node-server `isUserRequest` requires `KBearer` |
| Valid token but **401 "User not found"** | Keycloak email has no `users` doc in Mongo | `db.users.findOne({"local.email":"<email>"})` is null |
| Forced to `/conflict-users`, reload loop | **409** concurrent-user conflict (`uniqueId` cookie ≠ `user.local.uniqueId`) | 409 responses; two active sessions for one user |
| **403** on some calls | demo-user or no-active-license scope (`not-demo`/`licensed`) | response body `Demo user not authorized` / `License expired.` (had one, it lapsed) or `No active license.` (none applied) |
| **403** with body `code: "LICENSE_LIMIT"` | Free Tier cap: over `FREE_MAX_PROJECTS`/`FREE_MAX_EVALUATE_SAMPLES`, or a push from a second git repository into an already-linked project | `node-server/src/license/policy.ts` `licenseLimitError`; web-ui shows the **Free Tier "Contact us"** dialog (`web-ui/src/trial/FreeTierBlockedDialog.tsx`), not the plain contact-trial dialog, when `isFreeTier`. Each block also emits a `license_blocked` event (`trackLicenseBlocked`, `node-server/src/license/policy.ts`) tagged `source:'api'`+`action` — it only counts CLI/skill/MCP (API-key) attempts, not browser (`KBearer`) traffic (`authHandler.ts`) |
| **403** on a job-creation route, for an expired license or (single-user/chart install) no license record at all | `assertJobAllowedByLicense` (`node-server/src/license/policy.ts`) calls `assertHasLicense`, which throws when `hasNoLicense(license)` is true: either the license record has an `expirationDate` in the past, or there is no record and the server is in single-user mode (`config.get('isSingleUserMode')` — true for every chart install). Message reads `License expired.` when a non-TRIAL license record exists and lapsed, or `No active license.` otherwise (never had one, or only the first-run trial record). Exceptions: `Push`, `Population Exploration` and `Fetch Similar` stay reachable with no/expired license (`NO_LICENSE_OPEN_JOB_SUBTYPES`, `policy.ts`) — a push can create/advance a version with no active license at all (the CLI just skips `--eval`); only the other job-creation routes are gated | `node-server/src/license/policy.ts` `hasNoLicense`, `assertHasLicense`, `NO_LICENSE_OPEN_JOB_SUBTYPES`; `src/auth/authHandler.ts`'s `licensed` scope also calls `assertHasLicense`. `assertPushOriginAllowed` no longer calls any license-expiry check itself (removed) — it only gates the Free Tier single-git-origin rule. If a job type outside the allowlist still runs with no/expired license, that's the bug to chase |
| App shows a full-screen **"Activate your license" / "Waiting for activation…"** gate instead of the normal UI | license not yet activated (Free Tier pending registration) — distinct from the per-feature `FreeTierBlockedDialog` above; this pre-empts the whole app, not just one action | `web-ui/src/trial/ActivationScreen.tsx`, driven by `useAwaitingActivation.ts`; route override in `App.tsx`. Don't conflate with a `LICENSE_LIMIT` 403 — no API call was blocked here, the license simply isn't active yet |
| User signed out unexpectedly while active (no 401 seen) | **not** a failure — was possible pre-fix via a transient token-refresh rejection or a `checkLoginIframe` timeout; both now tolerated: `onTokenExpired`/api-client refresh failures only warn-and-retry, and `checkLoginIframe` is disabled, so only a genuine `onAuthLogout` (refresh token truly dead) ends the session | `web-ui/src/auth/AuthProvider.tsx`, `web-ui/src/core/api-client.tsx` — no `onAuthRefreshError` handler exists; console shows `Token refresh failed, retrying on next request` / `sending request anyway` instead of a forced logout |
| `/socket.io` returns HTML (`index.html`) instead of an engine.io handshake | ingress `/socket.io` path rule not matching (misroute) | `curl` the path; expect engine.io handshake, not HTML |
| CORS preflight (OPTIONS) fails | served cross-origin / basePath misconfigured | DevTools OPTIONS non-2xx |
| Live updates stop arriving (UI stale, needs manual refresh) | socket disconnect / `authentication_error`; or RabbitMQ consumer down | WS frame `authentication_error`; or rabbitmq queue depth growing with no consumer |
| `/reset-password` says email is unavailable (503 `EMAIL_RESET_UNAVAILABLE`) | node-server can't reach `email-relay.tensorleap.ai`: no egress, or a corporate proxy (node-server gets no proxy env); or `PASSWORD_RESET_RELAY_URL` empty | from the node-server pod `curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{}' https://email-relay.tensorleap.ai/v1/password-reset-code` expects `400`; codes never arrive → grep node-server logs for `relay responded` |
| No "Forgot password?" link on the login page | `tensorleap` login theme not loaded (ConfigMap `keycloak-tensorleap-theme` missing/unmounted) or a Keycloak upgrade changed `#kc-form-login` | `curl -s '<url>/auth/realms/tensorleap/protocol/openid-connect/auth?client_id=tensorleap-client&response_type=code&redirect_uri=<url>/' \| grep reset-password-link` finds nothing; Keycloak log `Failed to find login theme`; `kubectl get cm keycloak-tensorleap-theme` |

---

## B. Job won't start / stays PENDING

| Symptom | Root cause | Confirm |
|---|---|---|
| Job stuck `UNSTARTED`/`PENDING`, no pod | k8s Job created but pod unschedulable (no CPU/mem), or template/configmap missing | `kubectl describe job evaluate-<jobId>`; `kubectl get pods -l jobId=<jobId>`; node-server log `k8s engine-job-config was not found` ⇒ missing `engine-job-template-cm`/`engine-job-config` |
| Pod `Pending` "Unschedulable" | requested resources exceed node capacity (auto-settings too high for this machine) | `kubectl describe pod` Events: `Insufficient cpu/memory`; check the applied `resources` |
| `redis-<jobId>` Pending forever; main pod log `Redis pod is Unschedulable -- waiting for cluster resources` | no room for the per-job redis | `kubectl get pod redis-<jobId>`; free resources or lower sizing |
| Pod `ImagePullBackOff`/`ErrImagePull` (engine/generic/redis) | bad tag / registry unreachable / pippin build failed | `kubectl describe pod`; for redis the main pod fast-fails `Redis pod ... unrecoverable state` |
| generic-process / streaming-handler pod `START_ERROR` (e.g. slow/flaky containerd create, "context deadline exceeded") restarting but not yet failed | kubelet is retrying the container start; not reported as a job failure until restarts ≥ `HELPER_START_ERROR_MAX_RESTARTS` (default 8, ≈20-25 min of backoff) | orchestrator log `helper pod failed to start; the kubelet is retrying it, job not failed` (throttled) with `restarts`/`max_restarts`; the evaluate pod stays healthy meanwhile (`_pod_restart_count`/`_RETRYABLE_START_ROLES`, `deployment_manager.py`) |
| Hangs in pippin **init** container | dependency build/registry problem | init-container logs; Zot `/v2/_catalog` (see [05](05-testing-utils.md)) |
| Concurrency rejection | another Evaluate already running for the version, or per-user limit | POST `/evaluate/evaluate` returns `An evaluate job is already running` or **429** `CONCURRENT_EVALUATE_LIMIT` |

---

## C. Evaluate runs then fails (customer-code / data)

| Symptom | Root cause | Confirm |
|---|---|---|
| `generic-process-<jobId>` log `Sample generator failed`; UI warning | customer `preprocess`/`get_sample` raised | `kubectl logs deploy/generic-process-<jobId>`; a `SampleSerializableError` is pushed |
| Job FAILED `Evaluation failed due to too many discarded samples` | >20% of samples errored (success ratio < 0.8) | main pod `_validate_evaluated_samples`; job FAILED |
| Job FAILED `Dataset code had crashed` | `DatasetScriptException` at model/inference level | main pod stack trace; `FAILED` via RabbitMQ |
| Job FAILED on encoder contract | encoder returned non-`float32` ndarray / bad `channel_dim` / sample-id type mismatch | push-time validation `… validation failed: …`; reproduce locally with `tensorleap_integration_test()` |
| Evaluate/`-u foundation` job FAILED at start, error names a GPU card class | **Foundation embeddings** feature (SigLIP2/OWLv2 latent-space encoders, see [02-components.md](02-components.md)/[09-job-catalog.md](09-job-catalog.md)): `foundation/budget.py: plan_placement` couldn't find a budget row for the assigned GPU card — a structural config gap, not a per-run resource issue | engine pod log names the GPU card class with no matching budget entry; distinct from an OOMKill below |
| Plain Evaluate/Continue job (not `-u foundation`) on a project with a `foundation=` input FINISHES normally but shows a one-time UI **warning** "No GPU on this machine, so the foundation latent spaces of version '\<name\>' were not computed and are empty…" | no GPU visible to the encoders at job start (`gpu_is_visible()` false) — the whole foundation pass is skipped for every row, not a per-row encode failure; distinct from the `-u foundation`-alone case above, which fails the job instead | `LeapTrainer._notify_foundation_skipped`/`_start_foundation_columns` (`trainer/leaptrainer.py`), sent once per job; the pod log (`foundation columns skipped: no GPU for the encoders`) and the Evaluate status row say the same thing for users who don't see the banner |
| Evaluate/Continue job FINISHED but the foundation latent-space column is missing/partial for some rows | a per-row foundation encode failure is reported as a skip, not a job failure | Evaluate status row shows `foundation: image N rows … skipped (<reason>)`; job itself still FINISHED |

---

## D. Resource / infra (OOM, backpressure, ES)

| Symptom | Root cause | Confirm |
|---|---|---|
| Pod `OOMKilled` / exit **137** / phase `Evicted` | under-provisioned memory (auto-settings too low, batch too big) | `kubectl get pod -l jobId=<jobId>`; `kubectl describe pod`; orchestrator maps OOMKilled + exit 137 (on pods **not** being torn down) → `OOM_KILLED` and FAILs the job; exit 137 on a pod with `deletion_timestamp` set is teardown (`UNKNOWN`), not OOM. Knobs: machine type, `batch_memory_multiple`, `batchSize` |
| Throughput stalls mid-run | Redis backpressure: streaming-handler can't keep up | `LLEN` on the `streaming_evaluate_<jobId>_s<N>_queue` shard keys stays high (sharded, default 8 keys; `SCAN streaming_evaluate_*_queue` finds them); main pod push loop log repeats; streaming-handler replicas at max (20 per job) |
| Per-job redis crashes under load | `maxmemory-policy noeviction` + too-small redis → OOM instead of evict | `redis-cli INFO memory` `used_memory` near `maxmemory`; redis pod restart; job failure message is pod-role-specific (`getOOMFailureMessage`, `node-server/src/jobs/logic.ts`): redis OOM reads `OOMKilled: The run's Redis ran out of memory. Raise Redis Memory (GB)...`, streaming-handler OOM reads `...Raise Streaming Handler Memory (GB)...` — distinct from the generic `MAIN`/`WORKER`/`SLIM` fallback wording |
| ES `_count` lower than evaluated samples; partial/empty dashlets | streaming-handler dropped docs (NaN sanitation failure or bulk error) | streaming-handler log `failed to index docs to elasticsearch` (now `error`-level with `rejected`/`errors`/`job_id` fields; was `warning`-level with `err_vec`) |
| Job FAILED `API error (503): This may indicate low available disk space` (<150 GB free) | ES disk watermark | ES node disk; `kubectl get elasticsearch tl-elasticsearch` health |
| Dashlets empty, eval stalls writing metrics | ES CR unhealthy / operator issue | `kubectl get elasticsearch -n tensorleap`; ECK operator + ES pod logs |

---

## E. Status / feedback desync

| Symptom | Root cause | Confirm |
|---|---|---|
| Mongo job stuck `STARTED` but pod is gone | engine pod died before publishing `FAILED` | orchestrator `active_jobs_report` reconciles to FAILED after misses; compare Mongo vs `kubectl get job`; orchestrator logs |
| UI shows job "running" forever; dashlets never auto-refresh after completion | RabbitMQ down / consumer absent → status never published | rabbitmq mgmt UI queue `feedback` depth growing, no consumer; node-server reconnect logs; no `serverMessage` WS frames |
| Job FINISHED in Mongo but per-job pods linger | teardown delayed | engine Jobs keep `ttlSecondsAfterFinished=300`, so the finished main pod stays about 5 minutes; the other pods/deploys for the job should disappear shortly after FINISHED |
| A generic-process pod killed mid script-command/hook RPC (rolling restart, auto-sizer resize) now recovers in well under a minute instead of stalling | `WorkerGenericProcessor.exit_gracefully` hands the in-flight claim back to the redis queue immediately (`hand_back_in_progress`) instead of waiting out the old hardcoded 20-min stale-claim timeout; tunable via feature flags `SCRIPT_COMMAND_IN_PROGRESS_TIMEOUT_SECONDS` (default 120s) / `SCRIPT_COMMAND_HEARTBEAT_SECONDS` (default 30s) | a sibling generic-process pod picks up the handed-back command within one heartbeat interval; no multi-minute stall in the logs |
| A panel job (domain-gap, a SLIM_LS op with its own step list — labeling recommendation/balancing/unlabeled analysis/resplitting/manual insight/synthetic calibration, or SYNTHETIC) fails mid-pipeline but its progress-bar step list shows the in-flight step stuck `STARTED` instead of `FAILED` | fixed: `JobEvents.fail_started()` now flips every still-`STARTED` step to `FAILED` on the exception/failure path, before `close_snapshot(FAILED)` — called from `DomainGapJobRunner.run`, `WorkerSlimLSOps.run`/`execute_job`'s failure branch, and `WorkerSyntheticJob.run`/`post_running` | `engine/src_tensorleap/jobevents/jobevents.py:364` `fail_started`; call sites `enginevisualizer/domain_gap_job.py` (`DomainGapJobRunner.run`), `workers/workerslimlsops/workerslimlsops.py`, `workers/workersynthetic/workersynthetic.py`; if a step is seen `STARTED` in the UI/`get_snapshot()` after the job is `FAILED` in Mongo, that's a regression |
| A curation job (Pruning, synthetic data) or a pre-ONNX version fails with a readable reason | expected: `UserFacingJobError` sends its text as the job's error message (no samples match the filters; fewer than 3 training samples; all selected numeric metadata single-valued) | `engine/src_tensorleap/manager/manager.py` `except UserFacingJobError`; a generic error or traceback for these inputs is a regression |

---

## F. Dashlet "empty" — which empty? (decision tree)

```
Dashlet shows no chart
├─ "Loading..."                      → transient; wait / re-check
├─ "Sorry, there was an error..."    → getDashletFields failed → ES mapping endpoint / ES down  → check ES (05)
├─ "Training/Evaluation process is
│   required to visualize data"      → no aggregatable fields in mapping → eval never wrote usable metrics
├─ "Select a version to see data."   → user state: no version selected → select a version
├─ "No results found" (NoDataChart)  → getXYChart returned charts:[]
│     ├─ index missing               → GET /_cat/indices | grep <teamId>  (eval didn't finish / wrong version)
│     ├─ index exists, _count 0      → metrics never written (job FAILED upstream)
│     └─ filters exclude everything  → clear/relax global+local filters, recheck
└─ "No data" (single cell)           → that aggregation bucket is empty
```

(Texts and their sources: [03-data-flows.md](03-data-flows.md#dashlet-empty-state-taxonomy-do-not-conflate-these).)

---

## G. Bucket / payload

| Symptom | Root cause | Confirm |
|---|---|---|
| Population Exploration stuck on the "processing…" placeholder (no stable `id` any more — Guiding Tour ids removed) | presigned URL host not rewritten → browser hits an in-cluster MinIO host it can't reach; or X-Amz-Expires expired | DevTools: blob request DNS/timeout or **403 SignatureDoesNotMatch** |
| Vis image/blob 0-byte or `net::ERR` | same as above, or object missing in bucket | `mc ls` the expected path (see [05](05-testing-utils.md)) |

---

## Always-correlate checklist (when unsure)

1. `db.jobs.findOne({_id})` — status + failure reason.
2. `kubectl get pods -l jobId=<jobId>` — phase / restart / OOM.
3. `kubectl logs` the failing pod (`--previous` if it restarted).
4. For data issues: ES `_count` on `es_metrics_index` + redis `LLEN`.
5. For status-desync: rabbitmq `feedback` queue + node-server consumer.
6. For UI: the empty-state text + the matching Network/WS frame.
