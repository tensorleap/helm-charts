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
