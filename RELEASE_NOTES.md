# Release Notes - v1.6.129

**Release Date:** 2026-12-21
**Total Changes:** 50

---

## ✨ New Features & Improvements

- [EN-2691](https://tensorleap.atlassian.net/browse/EN-2691): VS Code: leap mcp config and the skills do not mention the "Start it now?" line that starts the Tensorleap tools
- [EN-2674](https://tensorleap.atlassian.net/browse/EN-2674): CSV downloads include all columns; allow selecting columns (default to sample ID only)
- [EN-2669](https://tensorleap.atlassian.net/browse/EN-2669): Domain-gap analysis created from top panel shares metadata across groups (domainA / domainB)
- [EN-2668](https://tensorleap.atlassian.net/browse/EN-2668): Integration finish report relay blocked by Codex auto-review consent
- [EN-2662](https://tensorleap.atlassian.net/browse/EN-2662): MCP: label next, run insights from MCP, filtered insights, insights settings, and tests
- [EN-2646](https://tensorleap.atlassian.net/browse/EN-2646): Support synthetic job in the MCP
- [EN-2651](https://tensorleap.atlassian.net/browse/EN-2651): Continue the product context skill to final implementation 
- [EN-2650](https://tensorleap.atlassian.net/browse/EN-2650): Implement debugging skills that helps user handling showstoppers
- [EN-2614](https://tensorleap.atlassian.net/browse/EN-2614): Investigate how to use smart controls from web-ui in the analysis report 
- [EN-2613](https://tensorleap.atlassian.net/browse/EN-2613): Implement comparison models job

## 🐛 Bug Fixes

- [EN-2699](https://tensorleap.atlassian.net/browse/EN-2699): Engine leaves a copy of every additional-metadata delta file on the shared volume (122 GB on leap-gpu-runner)
- [EN-2697](https://tensorleap.atlassian.net/browse/EN-2697): "Add regression test" link from a report creates the test but leaves the drawer on Failure Modes
- [EN-2696](https://tensorleap.atlassian.net/browse/EN-2696): GPU node snapshot is stale (Feb 2025) and the snapshot CI job slows down and breaks master
- [EN-2693](https://tensorleap.atlassian.net/browse/EN-2693): install.sh: the "connect your AI assistant" line is buried under 50 lines of help. It must be the last line
- [EN-2692](https://tensorleap.atlassian.net/browse/EN-2692): Skills tell the agent to send the user to a restart when only tl_status is listed, although one tl_status call brings the tools
- [EN-2690](https://tensorleap.atlassian.net/browse/EN-2690): Codex and Cursor: the session keeps only tl_status after the install, so the agent cannot call the Tensorleap tools
- [EN-2689](https://tensorleap.atlassian.net/browse/EN-2689): install.sh on master calls leap server prepare, which the latest release (v0.0.169) does not have
- [EN-2688](https://tensorleap.atlassian.net/browse/EN-2688): The installer's closing lines are printed once, to its terminal only. An agent that loses the terminal cannot get them back
- [EN-2687](https://tensorleap.atlassian.net/browse/EN-2687): Local install: the UI's 10.9 MB main script is served uncompressed, so sign-in never completes on a slow link
- [EN-2686](https://tensorleap.atlassian.net/browse/EN-2686): Failure Mode panel offers "Unlabeled" and "Get Label List (CSV)" when there are 0 samples to label, and downloads an empty CSV
- [EN-2680](https://tensorleap.atlassian.net/browse/EN-2680): Population exploration: one failed scatter download stays broken in that browser until the cache is cleared
- [EN-2679](https://tensorleap.atlassian.net/browse/EN-2679): Standalone server does not come back after reboot when another process takes the cluster API port
- [EN-2678](https://tensorleap.atlassian.net/browse/EN-2678): Domain-gap top panel: barplot labels, titles and axis issues, and full-view layout
- [EN-2677](https://tensorleap.atlassian.net/browse/EN-2677): Free Tier: installs on shared servers end up with no license ("License expired")
- [EN-2676](https://tensorleap.atlassian.net/browse/EN-2676): leap server install prints contradictory license lines on an already set-up server, and the "Using the Tensorleap license" line appears twice
- [EN-2675](https://tensorleap.atlassian.net/browse/EN-2675): leap mcp config fails on Claude Code when the skills ref changes between CLI versions
- [EN-2673](https://tensorleap.atlassian.net/browse/EN-2673): Make the user-facing failure notification of a failed evaluate carry the engine's first real error instead of the redis teardown error that follows it
- [EN-2671](https://tensorleap.atlassian.net/browse/EN-2671): version state- v/x at the platform and cli are not aligned 
- [EN-2667](https://tensorleap.atlassian.net/browse/EN-2667): Keep & regenerate failure modes: a run that finds nothing warns "based on these filters" although the user set no filters
- [EN-2666](https://tensorleap.atlassian.net/browse/EN-2666): Delete & regenerate failure modes: the current failure modes are deleted even when the run fails to start
- [EN-2665](https://tensorleap.atlassian.net/browse/EN-2665): Failure Modes drawer: the empty-state "Failure mode settings" button does not match the platform's blue buttons
- [EN-2664](https://tensorleap.atlassian.net/browse/EN-2664): DSO (1.6.114 AirGap): Wrong user
- [EN-2663](https://tensorleap.atlassian.net/browse/EN-2663): Engine logs a private key to Datadog (AUTH_SECRET)
- [EN-2661](https://tensorleap.atlassian.net/browse/EN-2661): leap server install fails when GitHub anonymous API rate limit is hit (helm chart lookup)
- [EN-2660](https://tensorleap.atlassian.net/browse/EN-2660): Support Tensorleap install with GPU on NVIDIA DGX Spark (ARM)
- [EN-2659](https://tensorleap.atlassian.net/browse/EN-2659): Unknown subcommands of `leap server`, `leap run`, `leap auth` and `leap projects` print help and exit 0
- [EN-2658](https://tensorleap.atlassian.net/browse/EN-2658): `leap server info` reports no installation in non-login shells when Tensorleap was installed with --data-dir
- [EN-2657](https://tensorleap.atlassian.net/browse/EN-2657): A run whose pod can never be scheduled stays running forever
- [EN-2656](https://tensorleap.atlassian.net/browse/EN-2656): `leap run info` doesn't show why a run failed when one of its pods died (out of memory, image pull, crash loop)
- [EN-2655](https://tensorleap.atlassian.net/browse/EN-2655): Out-of-memory message for a run's Redis or streaming handler names neither the pod nor the setting to raise
- [EN-2654](https://tensorleap.atlassian.net/browse/EN-2654): leap push -o <version> -u metadata creates a new version with no rows instead of updating the existing version
- [EN-2653](https://tensorleap.atlassian.net/browse/EN-2653): leap push --eval --no-wait: chained Evaluate can start before model is attached and fails with __init__ missing required arguments: model_id
- [EN-2652](https://tensorleap.atlassian.net/browse/EN-2652): Progress report shows rounded values (e.g. 17K/19K) instead of one decimal (17.6k/19k)
- [EN-2649](https://tensorleap.atlassian.net/browse/EN-2649): The fetch similar loading line keep moving after finish 
- [EN-2648](https://tensorleap.atlassian.net/browse/EN-2648): Update Mixpanel secret before March deprecation
- [EN-2647](https://tensorleap.atlassian.net/browse/EN-2647): Population exploration dashboard: top section not responding to hover or drag
- [EN-2645](https://tensorleap.atlassian.net/browse/EN-2645): leap mcp config vscode doesn't load Tensorleap MCP server under Windows + WSL
- [EN-2634](https://tensorleap.atlassian.net/browse/EN-2634): Long model names are only visible by hovering the tiny left corner of the model
- [EN-2629](https://tensorleap.atlassian.net/browse/EN-2629): Failure Mode Settings: no feedback when re-generate returns no failure modes, and delete dialog shown when none exist
- [EN-2619](https://tensorleap.atlassian.net/browse/EN-2619): Top panel: minimized split icons need distinct icons for 'coloring by new split' and 'coloring moving'
