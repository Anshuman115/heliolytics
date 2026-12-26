# Sign in with ChatGPT

The owner can use a ChatGPT plan for AI answers instead of an API key. The sign-in is OpenAI's flow for open-source apps, and it is a preview. The code is in `internal/chatgpt`.

## How it works

1. The app opens a port on `127.0.0.1` of the phone and calls `POST /api/ai/chatgpt/start` with that port. The server answers with the OpenAI page to open.
2. The owner signs in and agrees in the phone's browser. OpenAI sends the browser back to that port.
3. The app sends the callback query, unchanged, to `POST /api/ai/chatgpt/finish`. The server checks it, gets the tokens from OpenAI and checks them.

The app only carries the callback. The tokens stay on the server, and the values that make the callback useful (PKCE verifier, state, nonce) never leave its memory. An attempt lasts 10 minutes and works once. A new start replaces it. A server restart ends it.

| Route | Body | Answer |
|---|---|---|
| `POST /api/ai/chatgpt/start` | `{port}`, 1024 to 65535 | `{attemptId, authorizeUrl, redirectPath}` |
| `POST /api/ai/chatgpt/finish` | `{attemptId, query}` | `{email}`, null when OpenAI sent none |
| `DELETE /api/ai/chatgpt` | None | 204 |

All three are for the app only. `finish` answers 422 when the sign-in did not work:

| Code | Meaning |
|---|---|
| `ai_sign_in_needed` | The owner refused, the attempt is over, or a check failed |
| `ai_unreachable`, `ai_timeout` | OpenAI could not be reached |
| `ai_rate_limited`, `ai_failed` | OpenAI answered with an error |

An earlier sign-in keeps working in each of these cases. It is replaced only after the new one passed every check: the state, the client ID, the signature, issuer, audience, expiry and nonce of the ID token, the same account as before, and permission to use the plan.

## Registration

The first sign-in registers this server with OpenAI under the name Heliolytics and gets a client ID. Later sign-ins use that ID again, so OpenAI keeps one entry and one set of limits. The client ID belongs to one ChatGPT account and workspace.

The server also has a host ID, a random `urn:uuid:` value. It says nothing about the owner and stays the same for the life of the database.

## Tokens

An access token lasts one hour. The server renews it when less than five minutes are left. OpenAI replaces the refresh token each time, so the server stores the new pair and its expiry in one write before it uses them, and never sends two renewals at once.

A refresh token lasts 30 days from its last use. After 30 days without a question, or after the owner disconnects Heliolytics in the ChatGPT settings, OpenAI refuses the renewal. The app then asks for a new sign-in. A network error does not end the sign-in.

## What is stored

One row in `ai_chatgpt`: the host ID, the client ID, OpenAI's ID of the account, its email, the expiry time, and the two tokens. The tokens are encrypted with a key made from the database password, so a copy of the database does not reveal them. After a restore on a server with another database password, the owner signs in again. The ID token is checked and not kept.

Logs hold an error code and a fixed reason, never a token, a code, an email or a callback.

## Sign out

Signing out asks OpenAI to end the session, then erases everything except the host ID. If OpenAI cannot be reached, the server still erases its copy and logs that the sign-out was not confirmed. The owner can then disconnect Heliolytics in the ChatGPT settings.

The next sign-in registers again. This is how to change to another ChatGPT account or workspace.

## Limits of the preview

- The plan must allow it. OpenAI can refuse an account, a workspace or a region.
- Usage counts against the plan, and other apps share its limits. The owner sees and changes this at `https://chatgpt.com/settings/usage`.
- Only the streaming Responses API works, without storage at OpenAI. The model list comes from the plan.
- Questions and tool results go to `api.openai.com`.
- OpenAI does not tell the server when the owner disconnects it. The server learns it from the next refused call.
- OpenAI documents the browser and the app on one computer, and for a server it documents a sign-in on a computer and then a copy of the credentials. The phone callback above uses the same requests, but OpenAI does not describe it.
- OpenAI's [terms](https://openai.com/policies/sign-in-with-chatgpt-terms) want tokens stored "local and under the user's control, not in a remote or managed environment". Its [guide for self-hosted machines](https://developers.openai.com/siwc/token-sharing-open-source/self-hosted-vms) does store them on the owner's own server. Do not run this sign-in on a server that someone else manages for you.
- The same terms ask for the owner's consent before background use, such as briefs.
