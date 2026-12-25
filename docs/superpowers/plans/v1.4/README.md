# v1.4 build prompts

The "not set up" game features, split into small tasks. Run them **in order**, one per session.

Say this to Open Code, changing the file name each time:

> Read docs/superpowers/plans/v1.4/01-new-endpoints.md and do it.

The order matters. Claude builds some steps, and each needs the work above it merged.

| Done | Step | Who | Branch | What you get |
| --- | --- | --- | --- | --- |
| [ ] | 01-new-endpoints.md | Open Code | feat/v1.4-gate | App knows the newest endpoints |
| [ ] | 02-fake-gate.md | Open Code | feat/v1.4-gate | Fake server has an unfinished jump gate |
| [ ] | 03-gate-status.md | Open Code | feat/v1.4-gate | See what the gate needs |
| [ ] | 04-supply-by-hand.md | Open Code | feat/v1.4-gate | Deliver to the gate from a ship |
| [ ] | **Merge the gate PR** | You | | |
| [ ] | Automatic gate supply | Claude | own | Ships supply the gate, within your reserve |
| [ ] | 05-module-actions.md | Open Code | feat/v1.4-ships | Install and remove modules (server side) |
| [ ] | 06-module-panel.md | Open Code | feat/v1.4-ships | Modules on the ship page |
| [ ] | 07-factions.md | Open Code | feat/v1.4-ships | Factions page with reputation |
| [ ] | 08-supply-chain.md | Open Code | feat/v1.4-ships | What each good is made from |
| [ ] | **Merge the ships PR** | You | | |
| [ ] | Galaxy list, then galaxy map | Claude | own | Browse all systems |
| [ ] | 09-events.md | Open Code | feat/v1.4-extras | Game events in the Chronicle |
| [ ] | 10-agents-account.md | Open Code | feat/v1.4-extras | All players and your account |
| [ ] | **Merge the extras PR** | You | | |
| [ ] | Live departures and release 1.4.0 | Claude | own | Departure feed, version 1.4.0 |

After the last task on a branch, push it and open a PR. JP merges.
