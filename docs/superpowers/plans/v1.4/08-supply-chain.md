# 08 What each good is made from

Read `00-rules.md` first.

1. In `internal/world/`, fetch `GET /market/supply-chain` once and keep it in memory. The response maps each export to the imports it needs.
2. On the good page (`/markets/{waypoint}/{good}`), add "Made from" (its imports) and "Used to make" (exports that need it). Each name links to that good at a market in the home system if one is known, else plain text. Show nothing for an empty list.
3. The fake: serve a small map that matches its own goods.

Check: web tests with both lists, one list and none.

This is the last task on `feat/v1.4-ships`: push it and open a PR for JP to merge.
