# 10 All players and your account

Read `00-rules.md` first. Needs task 01.

1. New page `/agents`, linked from The Void on the Sanctum: players from `GET /agents`, one page of 20 per page load with next and previous links. Columns: symbol, headquarters, faction, credits, ships. Mark your own agent.
2. Settings page: an "Account" section with the account's email and creation date from `GET /my/account`, fetched when the page loads.
3. **Never decode, show or log the account token.** The generated type has no token field. Do not add one, and do not log the raw response body.
4. The fake: serve paged agents.

Check: web tests for paging and the account section. Add a fake account response that includes a `token` field and assert it appears in no page and no log.

This is the last task on `feat/v1.4-extras`: push it and open a PR for JP to merge.
