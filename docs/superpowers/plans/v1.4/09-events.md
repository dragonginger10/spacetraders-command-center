# 09 Game events in the Chronicle

Read `00-rules.md` first. Needs task 01.

1. `internal/refresher/`: poll `GET /my/agent/events` every 5 minutes at the same low priority as the other polls.
2. Add each new event to the Chronicle with kind `game` and the event's message. Remember seen event ids in a new table (goose migration), so a restart does not repeat them. Clear that table on a server reset (`internal/store/reset.go`).
3. Do not send these to the XMPP notifier.
4. Update the request table in `README.md` with the new poll.

Check: a test that polls twice and finds each event logged once. A failed poll is logged and nothing else happens.
