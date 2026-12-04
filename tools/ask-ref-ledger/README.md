# Ask Ref Ledger

Ask Ref Ledger appears in the website sidebar and the mobile app menu. Both clients use the Ref Ledger backend. The Android app needs a new build and the server needs to be running the matching backend.

## Set up development

1. Connect mongosh to the development MongoDB deployment, select the development database, then run `load("tools/ask-ref-ledger/seed-faq.js")` from the repository root. This creates the `refLedgerFAQ` collection and text index, and inserts five starter FAQs. Running it again preserves edits to existing entries.
2. Set `GROQ_API_KEY` in the Go server environment and restart the server. Optionally use `GROQ_MODEL` to select a different Groq model. It defaults to `openai/gpt-oss-20b`.
3. Sign in on web and Android. Try “How do I filter my games by official?” and check that the response includes the matching FAQ.

## Manage FAQs

Each document has a unique string `_id`, a `question`, an `answer`, a `keywords` string array, and a boolean `published` field. Keep published entries limited to generic product help. The collection is shared across accounts. You can edit it in Compass. Monitor editing requires a separate change to Ref Ledger Monitor.

Questions are used for MongoDB search. Only the published FAQ text is sent to Groq when multiple articles match. A single FAQ is shown directly. If Groq is unavailable, rate-limited, or has no API key configured, the matching FAQ articles still display.
