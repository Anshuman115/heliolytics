# AI settings and chats

The owner picks an AI service and a model in the app. The server then answers questions about the owner's own data. The model reads the data with the same tools that `/mcp` serves, and it can never write. A chat gets lengths of time as text, such as `2 h 5 min`; `/mcp` gives them as numbers. With AI off, the server writes no answer and no brief.

A question, up to 20 earlier messages of the chat and the results of the tools go to the chosen service. They hold health values, and journal notes when the model reads the journal.

The routes accept the token of the app only, for reads too. A dashboard or `mcp` token gets 403.

## Settings

| Route | Body | Answer |
|---|---|---|
| `GET /api/ai/settings` | None | The settings below |
| `PUT /api/ai/settings` | `service`, `baseUrl`, `model`, optional `key`, `headers` | `saved`, `checks`, `settings` |
| `PATCH /api/ai/settings` | `enabled`, `briefs`, or both | The settings |
| `DELETE /api/ai/settings` | None | 204. Erases the model, the key and the ChatGPT sign-in. Chats stay |
| `POST /api/ai/test` | None | `checks` of the saved model |
| `POST /api/ai/models` | `service`, `baseUrl`, optional `key`, `headers` | `models`: `id` and `name` |

The settings are `enabled`, `configured`, `briefs`, `service`, `baseUrl`, `host`, `model`, `keyHint`, `keyReadable`, `headerNames`, `testedAt`, `chatgpt` (`signedIn`, `email`, `needsSignIn`) and `services`, the choices with their usual addresses.

`PUT` first tries the model with made-up data. `checks` has `connected`, `model`, `streams`, `tools`, `millis` and, after a failure, `code`. The model is saved only when every check passes. A failed check is a 200 with `saved: false`, and `code` gives the reason.

- **Switches.** The first save turns AI and briefs on, and later saves keep both. A change to ChatGPT turns briefs off until the owner turns them on, because OpenAI wants consent before background use.
- **Turning AI off** stops the running answers. AI cannot be turned on while the key is unreadable or ChatGPT is signed out: that is 409 `ai_not_set_up`.
- **Address.** `https` anywhere, `http` only for a local or private address. Any other address gets 422 `ai_bad_address`.
- **ChatGPT** is the service `chatgpt`. It needs no address or key and ignores both. See [Sign in with ChatGPT](chatgpt-sign-in.md).

### The key

The key and the headers are write-only. The app sees the names of the headers and the last four characters of a key with 12 characters or more.

Leave `key` or `headers` out to keep the saved value. An empty value removes it. The saved values are used only for the service and address they were saved with, so a changed address never receives them.

They are encrypted with a key made from the database password (HKDF-SHA256, AES-256-GCM). A copy of the database or a backup does not reveal them as long as `DATABASE_URL` has a password, as in the standard installation. After a restore on a server with another database password, `keyReadable` is false and the owner types the key again.

## Chats

| Route | Body | Answer |
|---|---|---|
| `GET /api/ai/chats` | None | `chats`: the last 100 with `id`, `title`, `updatedAt` |
| `POST /api/ai/chats` | `text` | 202 with `chatId`, `questionId`, `answerId` |
| `DELETE /api/ai/chats` | None | 204. Deletes every chat |
| `GET /api/ai/chats/{id}` | None | `id`, `title`, `messages` oldest first |
| `DELETE /api/ai/chats/{id}` | None | 204 |
| `POST /api/ai/chats/{id}/messages` | `text` | 202, as above |
| `POST /api/ai/messages/{id}/stop` | None | 204, also when the answer has ended |
| `POST /api/ai/messages/{id}/retry` | None | 202, as above |
| `GET /api/ai/messages/{id}/stream` | None | The answer as it is written |

A question has 1 to 2000 characters. The first one gives the chat its title. A message has `id`, `role` (`user` or `assistant`), `text`, `status` (`running`, `done`, `stopped` or `failed`), `error`, `sources` and `createdAt`. A source names the data an answer used: `kind`, `label` and, where they apply, `id`, `metric`, `from` and `to`.

- One answer runs in a chat at a time. A second question gets 409 `ai_busy`.
- `retry` works on the last answer of a chat when it failed or was stopped, and keeps its ID. Any other answer gets 409 `ai_busy`.
- The server starts at most 100 answers in an IST day. Retries count. After that it answers 429 `ai_daily_limit`.
- An unknown chat or message gets 404 `not_found`.

### How an answer reads

The server asks the model for at most 60 words: a short bold answer first, then what helps, with at most three numbers (a length of time counts as one, dates and day counts do not count). A question for detail, reasoning or a list gets up to 120 words. A follow-up does not repeat earlier evidence unless asked.

- Sleep is in hours and minutes, and the sleep of a day includes its naps. The time asleep at night counts every session of the night without naps. The stages, wakes and score of one night describe its longest session.
- A "why" or a complaint of tiredness is read for the day or period asked about and what came before it, not for later days.
- For tiredness, sleep with naps is compared with the sleep target over that day and the 14 days ending on it, and a short night is named apart. Other "why" questions use only what bears on them.
- The answer gives one plausible reason with the fact behind it and, when useful, one thing to try. An association is not called a cause, and with no supported reason the answer says so.
- An average that rests on fewer days than its range says how many.
- A doctor is suggested for a diagnosis or medicine question, and for a complaint that is severe, lasting or worrying. An urgent symptom gets "get medical help now" and no data.

These are instructions, not a limit: the server does not cut an answer. `cmd/ai-eval` asks a real model about made-up data and checks the length, the numbers, the wording and the days it read. The turns of its sleepiness chat follow the model's own earlier answers.

### How an answer runs

The answer runs on the server and does not need the phone. The app can close the stream, sleep and come back. The server saves the text every 3 seconds and at the end. An answer can take 5 minutes.

When the server stops, a running answer ends as `failed` with `ai_interrupted` and keeps its text. After a crash, the next start marks the answers that were left running in the same way.

### The stream

The stream is server-sent events. It can be opened any number of times, by several readers, and after the end.

| Event | Data |
|---|---|
| `snapshot` | The message so far. Always first, and again when the text so far was not the answer |
| `using` | A source the model just read |
| `delta` | `text` to add |
| `done` | The final message. The stream then ends |

A comment line comes every 15 seconds. A stream that ends without `done` reached the request limit, or the server stopped. Open it again: the new `snapshot` has everything.

## Error codes

| Status | Code | Meaning |
|---|---|---|
| 409 | `ai_off` | AI is turned off |
| 409 | `ai_not_set_up` | No usable model is saved |
| 409 | `ai_busy` | The chat has a running answer, or this answer cannot be retried |
| 429 | `ai_daily_limit` | The answers of today are used up |
| 422 | `ai_bad_address` | The address is not allowed |

The other codes describe the AI service. They come in `checks.code`, in the `error` of an answer, and as 422 from `models`: `ai_unreachable`, `ai_key_rejected`, `ai_model_not_found`, `ai_no_tools`, `ai_rate_limited`, `ai_no_credit`, `ai_timeout`, `ai_sign_in_needed`, `ai_interrupted` and `ai_failed`.

## Logs

One line for each answer has its ID, the model, token counts, the time and a code. Questions, answers, tool results, journal text and keys are never logged.

## Key files

- `internal/api/ai_settings.go`: the settings, the checks and the model in use.
- `internal/api/ai_chats.go`, `internal/api/ai_runs.go`: the chats, the running answers and the stream.
- `internal/api/background.go`: work that outlives a request, and how it ends.
- `internal/secret`: the encryption.
- `internal/store/ai.go`, `sql/queries/ai.sql`: storage.
