<!-- agent-guide:start -->
# Tensorleap release notes

## For AI agents: how to read this file

Use this file to find out whether a Tensorleap upgrade needs work from the user, their integration code or their models. There is one `# Release Notes - vX.Y.Z` section per release, the most recently released first.

1. Find the installed version (`leap server info` prints `version:`) and the version being installed.
2. Read every release newer than the installed version, up to and including the one being installed. Actions add up across the releases an upgrade skips.
3. In each of those releases read only `Action required on upgrade`. Each entry says:
   - `Who`: who has to act.
   - `Affected if`: how to tell whether this install or project is affected.
   - `Do`: what to do, and whether before or after the upgrade.
   - `Otherwise`: what fails when it is skipped.
4. Check `Affected if` against the user's real setup before telling them to do anything. Report the entries that apply, and name the ones you could not check.

How to read what a release says under `Action required on upgrade`:

- An entry: the change needs work. Follow it.
- "No ticket in this release was marked as requiring action": the authors of the changes marked none.
- "Not assessed", or no such heading in that release: nobody recorded upgrade actions for it. This says nothing either way.
- A release that is not in this file was not assessed either.

The other sections list ticket titles for context. Do not conclude from a title that an action is required, or that none is. Ticket links open only for Tensorleap staff.

Example of an entry. It shows the format and is not a real change:

```
### EN-0000: H5 model import removed

- Who: anyone whose project uses a model stored as H5
- Affected if: a model version in the project was imported from a .h5 file
- Do: before the upgrade, convert the model to ONNX and import it as a new version
- Otherwise: evaluating those versions fails after the upgrade
```

---
<!-- agent-guide:end -->

# Release Notes - v1.6.131

**Release Date:** 2026-12-28
**Total Changes:** 200

---

## ⚠️ Action required on upgrade

No ticket in this release was marked as requiring action.

## ✨ New Features & Improvements

- [NGNB-343](https://tensorleap.atlassian.net/browse/NGNB-343): Add a warning-notification for 'generate insights from filter' that has no insights 
- [NGNB-357](https://tensorleap.atlassian.net/browse/NGNB-357): Recalculate OOD when regenerating insights
- [NGNB-364](https://tensorleap.atlassian.net/browse/NGNB-364): Auto memory increasing for streaming handler
- [NGNB-370](https://tensorleap.atlassian.net/browse/NGNB-370): Support multiple custom latent spaces per project
- [NGNB-371](https://tensorleap.atlassian.net/browse/NGNB-371): Enable OOD and Domain-gap insights for custom latent spaces
- [NGNB-402](https://tensorleap.atlassian.net/browse/NGNB-402): Fix parent-based instance latent space to support dynamic shapes
- [NGNB-403](https://tensorleap.atlassian.net/browse/NGNB-403): Update code-loader to support instance custom ls
- [NGNB-468](https://tensorleap.atlassian.net/browse/NGNB-468): Implement 'Fix Aggressor' functionality for collections
- [NGNB-469](https://tensorleap.atlassian.net/browse/NGNB-469): Enable aggressor fixing to fetch data from additional split
- [NGNB-492](https://tensorleap.atlassian.net/browse/NGNB-492): Add unique path for additional set with GT
- [NGNB-493](https://tensorleap.atlassian.net/browse/NGNB-493): Support "additional set" across platform wherever unlabelled data is supported
- [NGNB-497](https://tensorleap.atlassian.net/browse/NGNB-497): Implement Claude analysis application for insights
- [NGNB-501](https://tensorleap.atlassian.net/browse/NGNB-501): allow training aggressors in fixing flow
- [NGNB-502](https://tensorleap.atlassian.net/browse/NGNB-502): Unlabeled pool | don't recommend synthetic additional samples in Label Next, Unlabelled Data and aggressor fixing
- [NGNB-503](https://tensorleap.atlassian.net/browse/NGNB-503): Generic pod OOM when integrations return many full-size instance masks (FP discovery, GT masks)
- [NGNB-508](https://tensorleap.atlassian.net/browse/NGNB-508): Improve aggressor fixing od
- [NGNB-519](https://tensorleap.atlassian.net/browse/NGNB-519): Update tensorleap-integration-creation skill for sample ids and additional-set labeling candidates
- [NGNB-520](https://tensorleap.atlassian.net/browse/NGNB-520): Make analysis skill aware of the new additional set as unlabeled and train aggressor in fixing recommendation behavior
- [NGNB-522](https://tensorleap.atlassian.net/browse/NGNB-522): Update integration skill with the new FP decorator (adaptive thresholding)
- [NGNB-539](https://tensorleap.atlassian.net/browse/NGNB-539): Aggressor fixing diversity (1/3): redundancy benchmark, reproduce Or's findings, root cause
- [NGNB-540](https://tensorleap.atlassian.net/browse/NGNB-540): Aggressor fixing diversity (2/3): literature review, solutions on the benchmark, richer benchmark
- [NGNB-541](https://tensorleap.atlassian.net/browse/NGNB-541): Aggressor fixing diversity (3/3): ship to production, publish benchmark and results
- [NGNB-542](https://tensorleap.atlassian.net/browse/NGNB-542): Update integration skill to be aware of the dynamic threshold tiers per unlabaled count
- [NGNB-543](https://tensorleap.atlassian.net/browse/NGNB-543): Aggressor fixing diversity (1/3): redundancy benchmark, reproduce Or's findings, root cause
- [NGNB-544](https://tensorleap.atlassian.net/browse/NGNB-544): Aggressor fixing diversity (2/3): literature review, solutions on the benchmark, richer benchmark
- [NGNB-545](https://tensorleap.atlassian.net/browse/NGNB-545): Aggressor fixing diversity (1/3): redundancy benchmark, reproduce Or's findings, root cause
- [NGNB-546](https://tensorleap.atlassian.net/browse/NGNB-546): Aggressor fixing diversity (2/3): literature review, solutions on the benchmark, richer benchmark
- [NGNB-98](https://tensorleap.atlassian.net/browse/NGNB-98): Two poulations comparison
- [NGNB-102](https://tensorleap.atlassian.net/browse/NGNB-102): Element instance improvements
- [NGNB-112](https://tensorleap.atlassian.net/browse/NGNB-112): custom ltentspace training on user meatadata
- [NGNB-204](https://tensorleap.atlassian.net/browse/NGNB-204): Fix heatmap
- [NGNB-205](https://tensorleap.atlassian.net/browse/NGNB-205): Fix heatmap
- [NGNB-236](https://tensorleap.atlassian.net/browse/NGNB-236): Detect and notify memory leak and code integration that consume too much
- [NGNB-206](https://tensorleap.atlassian.net/browse/NGNB-206): Fix heatmap instances
- [NGNB-207](https://tensorleap.atlassian.net/browse/NGNB-207): better visualization (use blur in visualizations)
- [NGNB-208](https://tensorleap.atlassian.net/browse/NGNB-208): automatic misslableing
- [NGNB-209](https://tensorleap.atlassian.net/browse/NGNB-209): multiple metadata per instance (not just name) 
- [NGNB-334](https://tensorleap.atlassian.net/browse/NGNB-334): Job shell: WorkerSyntheticJob, JobTypeEnum, SyntheticJobRequest, dispatch wiring
- [NGNB-335](https://tensorleap.atlassian.net/browse/NGNB-335): Sim config loading from DatasetSetup/Mongo on job start
- [NGNB-336](https://tensorleap.atlassian.net/browse/NGNB-336): Single trial: sample generation via generic workers
- [NGNB-337](https://tensorleap.atlassian.net/browse/NGNB-337): Single trial: inference + LS collection
- [NGNB-339](https://tensorleap.atlassian.net/browse/NGNB-339): Elastic indexing + pop explorer: Additional Set with sample metadata
- [NGNB-340](https://tensorleap.atlassian.net/browse/NGNB-340): Results filter: construct and return filter on job completion
- [NGNB-345](https://tensorleap.atlassian.net/browse/NGNB-345): Unified Optuna interface: replay/ask/tell primitives + slim refactor + Loop scaffold
- [NGNB-346](https://tensorleap.atlassian.net/browse/NGNB-346): Replace `_mock_suggest` with real Optuna in engine job
- [NGNB-347](https://tensorleap.atlassian.net/browse/NGNB-347): Multi-iteration loop with in-memory study lifetime
- [NGNB-348](https://tensorleap.atlassian.net/browse/NGNB-348): Convergence: max_iters + stale stopping (hardcoded defaults)
- [NGNB-349](https://tensorleap.atlassian.net/browse/NGNB-349): End-to-end determinism: seeding contract
- [NGNB-350](https://tensorleap.atlassian.net/browse/NGNB-350): Integration test: two mock requests → two different filters
- [NGNB-351](https://tensorleap.atlassian.net/browse/NGNB-351): PR fixes — address review comments
- [NGNB-353](https://tensorleap.atlassian.net/browse/NGNB-353): Engine SimulationInstance carries sim_config (engine-side prereq)
- [NGNB-356](https://tensorleap.atlassian.net/browse/NGNB-356): PR fixes and merge
- [NGNB-69](https://tensorleap.atlassian.net/browse/NGNB-69): insight csv return too many samples
- [NGNB-70](https://tensorleap.atlassian.net/browse/NGNB-70): move hub to code mapping
- [NGNB-71](https://tensorleap.atlassian.net/browse/NGNB-71): move celebA to use code mapping
- [NGNB-72](https://tensorleap.atlassian.net/browse/NGNB-72): add option to use custom latent space in PE
- [NGNB-73](https://tensorleap.atlassian.net/browse/NGNB-73): input decorator inside input decorator batch bug
- [NGNB-74](https://tensorleap.atlassian.net/browse/NGNB-74): module cache fix for cloud env
- [NGNB-75](https://tensorleap.atlassian.net/browse/NGNB-75): Platform do not ignore fault samples, warn and collapse
- [NGNB-77](https://tensorleap.atlassian.net/browse/NGNB-77): We have a problem with filtering strings
- [NGNB-78](https://tensorleap.atlassian.net/browse/NGNB-78): evaluates are really slow due to metrics queue being full
- [NGNB-79](https://tensorleap.atlassian.net/browse/NGNB-79): mapping small fixes
- [NGNB-80](https://tensorleap.atlassian.net/browse/NGNB-80): bugfix duplication json file
- [NGNB-83](https://tensorleap.atlassian.net/browse/NGNB-83): Latent space banchmark + improvements
- [NGNB-84](https://tensorleap.atlassian.net/browse/NGNB-84): Add array type support in decoretors
- [NGNB-85](https://tensorleap.atlassian.net/browse/NGNB-85): Prepare and support instances for Elbit
- [NGNB-86](https://tensorleap.atlassian.net/browse/NGNB-86): mapping bugs
- [NGNB-87](https://tensorleap.atlassian.net/browse/NGNB-87): cannot install and works with sklearn
- [NGNB-88](https://tensorleap.atlassian.net/browse/NGNB-88): support dynamic shape
- [NGNB-90](https://tensorleap.atlassian.net/browse/NGNB-90): mapping final fixes
- [NGNB-91](https://tensorleap.atlassian.net/browse/NGNB-91): reduce engine dependencies
- [NGNB-92](https://tensorleap.atlassian.net/browse/NGNB-92): investigate memory leak
- [NGNB-93](https://tensorleap.atlassian.net/browse/NGNB-93): Bugfix visualizer missing on heatmap failure
- [NGNB-94](https://tensorleap.atlassian.net/browse/NGNB-94): combine validate asset and import model
- [NGNB-95](https://tensorleap.atlassian.net/browse/NGNB-95): Improve error from curropt model file
- [NGNB-96](https://tensorleap.atlassian.net/browse/NGNB-96): Improve error logging for file not found
- [NGNB-99](https://tensorleap.atlassian.net/browse/NGNB-99): empty error notification when missing file in yaml
- [NGNB-100](https://tensorleap.atlassian.net/browse/NGNB-100): CLIP project
- [NGNB-101](https://tensorleap.atlassian.net/browse/NGNB-101): Latent space DB
- [NGNB-103](https://tensorleap.atlassian.net/browse/NGNB-103): Investigate CLIP onnx failed in evaluate
- [NGNB-104](https://tensorleap.atlassian.net/browse/NGNB-104): Improve clustering (maybe use knn>)
- [NGNB-105](https://tensorleap.atlassian.net/browse/NGNB-105): LS DB enrichments
- [NGNB-108](https://tensorleap.atlassian.net/browse/NGNB-108): bugfix - Loss have to be connected to GT
- [NGNB-109](https://tensorleap.atlassian.net/browse/NGNB-109): speedup corr metadata calculateion on PE
- [NGNB-110](https://tensorleap.atlassian.net/browse/NGNB-110): use faiss with subset selector for duplications
- [NGNB-111](https://tensorleap.atlassian.net/browse/NGNB-111): Add corr metadata to domain gap
- [NGNB-113](https://tensorleap.atlassian.net/browse/NGNB-113): Aggressor fixing benchmark design
- [NGNB-114](https://tensorleap.atlassian.net/browse/NGNB-114): E2E use-case Integration
- [NGNB-115](https://tensorleap.atlassian.net/browse/NGNB-115): Labelling new job and interface
- [NGNB-116](https://tensorleap.atlassian.net/browse/NGNB-116): Aggressors QA on 4 use-cases + improving correlated metadata and low samples
- [NGNB-117](https://tensorleap.atlassian.net/browse/NGNB-117): Charactarise diffusion values and technical gaps
- [NGNB-118](https://tensorleap.atlassian.net/browse/NGNB-118): Dataset Balancing benchmark design and literature review
- [NGNB-120](https://tensorleap.atlassian.net/browse/NGNB-120): Improve PE Heatmaps
- [NGNB-121](https://tensorleap.atlassian.net/browse/NGNB-121): Return code integration errors message (after revert)
- [NGNB-122](https://tensorleap.atlassian.net/browse/NGNB-122): E2E use-case platform research
- [NGNB-123](https://tensorleap.atlassian.net/browse/NGNB-123): E2E use-case blog
- [NGNB-124](https://tensorleap.atlassian.net/browse/NGNB-124): Pop Explorer runtime optimization
- [NGNB-125](https://tensorleap.atlassian.net/browse/NGNB-125): Add code-loader validation to prediction type equals to number of labels
- [NGNB-126](https://tensorleap.atlassian.net/browse/NGNB-126): Bugfix - Input encoder not connected to the model
- [NGNB-202](https://tensorleap.atlassian.net/browse/NGNB-202): Fix Infineon CV model
- [NGNB-210](https://tensorleap.atlassian.net/browse/NGNB-210): Webinar prep
- [NGNB-211](https://tensorleap.atlassian.net/browse/NGNB-211): Add infra for leap push --evaluate on ubuntu on all use-cases we have
- [NGNB-213](https://tensorleap.atlassian.net/browse/NGNB-213): Add LablledData subset
- [NGNB-214](https://tensorleap.atlassian.net/browse/NGNB-214): Better simulated data design
- [NGNB-215](https://tensorleap.atlassian.net/browse/NGNB-215): DS curation style job for better simulated data
- [NGNB-216](https://tensorleap.atlassian.net/browse/NGNB-216): Slim job automatic memory settings
- [NGNB-217](https://tensorleap.atlassian.net/browse/NGNB-217): Generic process Automatic memory settings
- [NGNB-218](https://tensorleap.atlassian.net/browse/NGNB-218): EVALUATE automatic memory settings
- [NGNB-219](https://tensorleap.atlassian.net/browse/NGNB-219): Add automatic test to aggresor
- [NGNB-221](https://tensorleap.atlassian.net/browse/NGNB-221): Prepare infra for simulated metadata algo
- [NGNB-223](https://tensorleap.atlassian.net/browse/NGNB-223): check multiple ls on agressors benchmark
- [NGNB-225](https://tensorleap.atlassian.net/browse/NGNB-225): Review ls extraction after watching videos
- [NGNB-228](https://tensorleap.atlassian.net/browse/NGNB-228): Finalize infineon ts - r2, ls metadata, gaps list, new model
- [NGNB-229](https://tensorleap.atlassian.net/browse/NGNB-229): Visualization for Webinar
- [NGNB-230](https://tensorleap.atlassian.net/browse/NGNB-230): rabbitMQ interface to publish insights by session run
- [NGNB-231](https://tensorleap.atlassian.net/browse/NGNB-231): Split PE to insights and display jobs
- [NGNB-232](https://tensorleap.atlassian.net/browse/NGNB-232): Keep clusters file by session run in the bucket
- [NGNB-233](https://tensorleap.atlassian.net/browse/NGNB-233): support metric direction, and metrics for insight change after eval
- [NGNB-234](https://tensorleap.atlassian.net/browse/NGNB-234): Simulated data work
- [NGNB-235](https://tensorleap.atlassian.net/browse/NGNB-235): Finalize Aggressor fixing benchmark
- [NGNB-237](https://tensorleap.atlassian.net/browse/NGNB-237): Add support for min max params in optuna script
- [NGNB-238](https://tensorleap.atlassian.net/browse/NGNB-238): Aggressor fixing debug celebA
- [NGNB-239](https://tensorleap.atlassian.net/browse/NGNB-239): Add testing script for e2d simulation data in the system
- [NGNB-242](https://tensorleap.atlassian.net/browse/NGNB-242): bug in code-loader related to reporting errors
- [NGNB-243](https://tensorleap.atlassian.net/browse/NGNB-243): support SamplePreprocessResponse as the only input
- [NGNB-244](https://tensorleap.atlassian.net/browse/NGNB-244): Incorrect error message in platform
- [NGNB-245](https://tensorleap.atlassian.net/browse/NGNB-245): Debug Elbit errors for weighting
- [NGNB-246](https://tensorleap.atlassian.net/browse/NGNB-246): agressor fixing imlemenation
- [NGNB-248](https://tensorleap.atlassian.net/browse/NGNB-248): add tag of over fitting for aggresors
- [NGNB-249](https://tensorleap.atlassian.net/browse/NGNB-249): Distinguish between correlated metadata to unique metadata
- [NGNB-250](https://tensorleap.atlassian.net/browse/NGNB-250): Sample Analyisis visualization Bug for instances
- [NGNB-251](https://tensorleap.atlassian.net/browse/NGNB-251): SLIM JOBS in batching for reducing memory usage and support very large dataset (up to 100M samples)
- [NGNB-253](https://tensorleap.atlassian.net/browse/NGNB-253): reduce disc usage
- [NGNB-328](https://tensorleap.atlassian.net/browse/NGNB-328): Synthetic Improvements: Create Engine Job with generics
- [NGNB-330](https://tensorleap.atlassian.net/browse/NGNB-330): Synthetic Job: Engine-Optuna Interface
- [NGNB-331](https://tensorleap.atlassian.net/browse/NGNB-331): Optuna Optimization
- [NGNB-332](https://tensorleap.atlassian.net/browse/NGNB-332): Synthetic Data: End2End
- [NGNB-344](https://tensorleap.atlassian.net/browse/NGNB-344): Scalar multi-output metric handlers pass validation and ignore their authored direction and compute_insights during insight generation
- [NGNB-361](https://tensorleap.atlassian.net/browse/NGNB-361): OOM in sony recreation
- [NGNB-365](https://tensorleap.atlassian.net/browse/NGNB-365): NVIDIA Simulation Opt with COSMOS
- [NGNB-373](https://tensorleap.atlassian.net/browse/NGNB-373): Support batched inputs interfaces in the code-loader
- [NGNB-375](https://tensorleap.atlassian.net/browse/NGNB-375): Ensure engine support batched inputs in both the evaluate and the visualize phase.
- [NGNB-382](https://tensorleap.atlassian.net/browse/NGNB-382): Move skill tests into the skills repo
- [NGNB-383](https://tensorleap.atlassian.net/browse/NGNB-383): Fix claude harness kill during push+eval
- [NGNB-385](https://tensorleap.atlassian.net/browse/NGNB-385): Leap report via Slack
- [NGNB-386](https://tensorleap.atlassian.net/browse/NGNB-386): Top Panel

## 🐛 Bug Fixes

- [NGNB-196](https://tensorleap.atlassian.net/browse/NGNB-196): validate assets doesnt fail when there is exception in metrics or visualizers
- [NGNB-197](https://tensorleap.atlassian.net/browse/NGNB-197): delete dataset parse error message
- [NGNB-203](https://tensorleap.atlassian.net/browse/NGNB-203): Fetch SImilar after aggressor filtering doesn't work
- [NGNB-333](https://tensorleap.atlassian.net/browse/NGNB-333): Color by / hover / size - in pop explor header: remove rank_by_default....
- [NGNB-359](https://tensorleap.atlassian.net/browse/NGNB-359): Improve error message when @integration_test is missing
- [NGNB-360](https://tensorleap.atlassian.net/browse/NGNB-360): Evaluate skipping steps in synth-opt-interface-demo to fix population exploration block
- [NGNB-363](https://tensorleap.atlassian.net/browse/NGNB-363): Fix Out of Memory (OOM) error in auto settings for Sony use-case
- [NGNB-369](https://tensorleap.atlassian.net/browse/NGNB-369): Investigate Sony server crash after version upgrade and resource adjustment
- [NGNB-376](https://tensorleap.atlassian.net/browse/NGNB-376): Fix float16 overflow in input-indicator 'std' calculation
- [NGNB-377](https://tensorleap.atlassian.net/browse/NGNB-377): Remove confusion matrix metrics from pop explorer dropdowns
- [NGNB-378](https://tensorleap.atlassian.net/browse/NGNB-378): TypeError in semantic latent space: ufunc 'isnan' not supported for input types
- [NGNB-391](https://tensorleap.atlassian.net/browse/NGNB-391): Inconsistency between engine and codeloader
- [NGNB-392](https://tensorleap.atlassian.net/browse/NGNB-392): Fix integer rounding/type casting in metric average presentation
- [NGNB-393](https://tensorleap.atlassian.net/browse/NGNB-393): Population Explorer missing when insights are skipped in DSO evaluate job
- [NGNB-395](https://tensorleap.atlassian.net/browse/NGNB-395): Investigate crash in evaluate process after one hour duration for Sony
- [NGNB-396](https://tensorleap.atlassian.net/browse/NGNB-396): Verify active learning & aggressor fixing are not negatively impacted from unlabeled not in PCA
- [NGNB-398](https://tensorleap.atlassian.net/browse/NGNB-398): Fix float16 downcasting discrepancy between engine and code loader
- [NGNB-399](https://tensorleap.atlassian.net/browse/NGNB-399): Fix TypeError in failure_aligned_projection_head when metric contains None values
- [NGNB-464](https://tensorleap.atlassian.net/browse/NGNB-464): Add predictions to the instance pipeline
- [NGNB-465](https://tensorleap.atlassian.net/browse/NGNB-465): Fix sub-insights being wrongly flagged as training failures
- [NGNB-466](https://tensorleap.atlassian.net/browse/NGNB-466): Optimize Disk for Dev account
- [NGNB-467](https://tensorleap.atlassian.net/browse/NGNB-467): Build a Demo for StackAV
- [NGNB-470](https://tensorleap.atlassian.net/browse/NGNB-470): Fix crash in pop explore when switching to failure aligned latent space
- [NGNB-474](https://tensorleap.atlassian.net/browse/NGNB-474): Labeling recommendation: runs on all LS when there is a dropdown to choose one
- [NGNB-475](https://tensorleap.atlassian.net/browse/NGNB-475): Fix batch size inconsistency in visualizations during push override
- [NGNB-476](https://tensorleap.atlassian.net/browse/NGNB-476): Investigate bloated memory requests in auto-settings-generic for Sony environment
- [NGNB-478](https://tensorleap.atlassian.net/browse/NGNB-478): Make the skill use MCP
- [NGNB-479](https://tensorleap.atlassian.net/browse/NGNB-479): Aggressor fixing charactarization
- [NGNB-480](https://tensorleap.atlassian.net/browse/NGNB-480): Pruning run-time 
- [NGNB-482](https://tensorleap.atlassian.net/browse/NGNB-482): Splitting does not working on Sonys EC2 
- [NGNB-484](https://tensorleap.atlassian.net/browse/NGNB-484): Fix incorrect sample ID mapping in visualizers for batch sizes greater than 1
- [NGNB-485](https://tensorleap.atlassian.net/browse/NGNB-485): Fix OOM and performance issues in latent space auto settings
- [NGNB-486](https://tensorleap.atlassian.net/browse/NGNB-486): Fix 'Continue evaluate' functionality for instance level projects
- [NGNB-487](https://tensorleap.atlassian.net/browse/NGNB-487): Improve Copilot integration skill autonomy for passive task monitoring
- [NGNB-488](https://tensorleap.atlassian.net/browse/NGNB-488): Fix OOM in instance-level evaluate due to samples without instances
- [NGNB-489](https://tensorleap.atlassian.net/browse/NGNB-489): Use Claude to solve training/under-represented aggressor without new data
- [NGNB-491](https://tensorleap.atlassian.net/browse/NGNB-491): Prevent selection of unlabeled samples in pop explorer when aggressor fixing is enabled
- [NGNB-495](https://tensorleap.atlassian.net/browse/NGNB-495): Visualizers Calculation jobs failing with OOM on Lumana cloud environment
- [NGNB-496](https://tensorleap.atlassian.net/browse/NGNB-496): Fix missing None values for empty images in OD recall and precision metrics
- [NGNB-498](https://tensorleap.atlassian.net/browse/NGNB-498): Aggressor fixing improvement
- [NGNB-499](https://tensorleap.atlassian.net/browse/NGNB-499): Additional samples
- [NGNB-500](https://tensorleap.atlassian.net/browse/NGNB-500): Improve Analyze Skill
- [NGNB-506](https://tensorleap.atlassian.net/browse/NGNB-506): Slim jobs do not have progress bars
- [NGNB-507](https://tensorleap.atlassian.net/browse/NGNB-507): Synthetic job should have steps
- [NGNB-533](https://tensorleap.atlassian.net/browse/NGNB-533): DSO (1.6.114 AirGap): OOM error during Eval job
- [NGNB-554](https://tensorleap.atlassian.net/browse/NGNB-554): Runtime-optimization skill crashes on integrations with per-object metrics
- [NGNB-559](https://tensorleap.atlassian.net/browse/NGNB-559): Splitting with "split across" metadata produces wrong splits and reports success
- [NGNB-560](https://tensorleap.atlassian.net/browse/NGNB-560): DS-Curation jobs that fail because of the data show "General error, please contact Tensorleap support"

## 📝 Other

- [NGNB-190](https://tensorleap.atlassian.net/browse/NGNB-190): Learned latent space
- [NGNB-191](https://tensorleap.atlassian.net/browse/NGNB-191): Latent space optimization
- [NGNB-192](https://tensorleap.atlassian.net/browse/NGNB-192): Aggressors fixing
- [NGNB-199](https://tensorleap.atlassian.net/browse/NGNB-199): Training set balancing
- [NGNB-212](https://tensorleap.atlassian.net/browse/NGNB-212): Better Simulated data
- [NGNB-227](https://tensorleap.atlassian.net/browse/NGNB-227): Flatten insights
