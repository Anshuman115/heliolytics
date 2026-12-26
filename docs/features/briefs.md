# Briefs

A brief is a short text that the owner's AI model writes from numbers the server worked out. There are two: a morning note of at most 3 sentences and 60 words, and a weekly review of at most 6 sentences and 120 words. No brief is written while AI is off, not set up, or its briefs are switched off.

## When one is written

The server looks after each committed upload. The upload answers at once and never waits for the model. There is no timer, because new data arrives only with an upload. `GET /api/briefs` for today also starts a brief that is due and missing.

- **Morning**: only for today, once today has a main sleep and a strap score. Without a score it is written two hours after the end of the sleep.
- **Week**: the last full week by the profile's week start, on the first two days of the new week, when at least 4 days were recorded.

A brief is written again only when its input changed, and at most 3 times a day. When the AI service fails, nothing is saved and it does not count as one of the three. The next upload or read tries again, but not within 10 minutes. A server restart ends that wait.

## What the model gets

One small JSON, with no name, date, note text or raw sample:

- **Morning**: last night's sleep against the need, the overnight signals against their usual band, readiness with its band and verdict, and yesterday's load, workouts, steps and journal tags. An own tag is sent as it was typed.
- **Week**: averages of steps, HRV, resting heart rate, sleep, sleep score and readiness against the week before, with workouts, active minutes, step goal days and the busiest day. A comparison needs 4 days in each week.

The values come from the functions behind `daily-metrics`, `your-normal` and `week-summary`.

## Checks before saving

A text is refused when it is empty, longer than 1.5 times its word limit, has a link, or has a number that is not in the input. A rounded value, minutes written as hours and minutes, a clock time of the input and counting words up to twelve are allowed. A percentage, or a word such as "twice" or "doubled", never is. The model gets one more try. After a second refusal the server stores no text and does not ask again for the same input.

The check covers numbers only. It cannot tell whether a number is used for the right thing, or whether the advice fits.

## Route

`GET /api/briefs?date=` is for the app only and defaults to today. It returns `dayKey`, `morning` (`text`, `createdAt`), `week` (`weekStart`, `text`, `createdAt`) and `writing`. `week` is the week that ended before the week of `date`, on the first two days of that week only. A missing brief is null. `writing` is true while a brief is being written or was just started by this read. A repeated or malformed `date` gets 400 `invalid_date`.

Logs hold the kind, model, token counts, the reason of a refusal and an error code. They never hold the text or the input.

## Key files

- `internal/briefs`: when one is due, the prompts, the checks and the writer.
- `internal/api/briefs.go`: the route and the numbers.
- `internal/store/briefs.go`, `sql/queries/briefs.sql`: storage.
