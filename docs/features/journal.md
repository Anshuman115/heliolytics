# Journal

The journal holds up to 8 tags and one note of up to 500 characters for an IST day. It works with AI off. Every signed-in app and dashboard can read it; only the app can write it.

## Tags

The fixed tags are `alcohol`, `late_meal`, `late_caffeine`, `travel`, `ill` and `stressed`. An own tag has 1 to 24 letters, digits, spaces or hyphens, in any script. The server stores a tag trimmed and in lower case, and drops a repeat. A fixed tag typed with spaces or hyphens, such as "Late meal", is stored as the fixed tag.

## Routes

`GET /api/journal?from&to` returns `days`, oldest first, each with `dayKey`, `tags` and `text`. A day without an entry is left out. `ownTags` lists at most 20 own tags over all days, most used first.

`PUT /api/journal/{date}` accepts `{"tags":[...],"text":"..."}` with both keys and returns the stored day. Empty tags with an empty text delete the day. A malformed date or a day after today gets 400 `invalid_date`. A tag or text that is not allowed, or a missing or extra key, gets 400 `invalid_body`. The body cap is 16 KiB.

`GET /api/journal/effects` compares the nights after each tag with the other nights.

## Effects

- The window runs from the first journal day to today, and has at most 180 days. `from` and `to` name it. Without an entry both are today.
- A tag on day D belongs to the night that ends on day D+1. A tag of today has no night yet.
- "Other" is every other day of the window, with or without an entry. A missing night counts on neither side.
- `hrv` is in ms, `restingHr` in bpm, `sleepMins` in min, `sleepScore` and `readiness` in points. The values are those of the day rows, and `readiness` is the strap's score.
- `with` and `other` are averages, and `change` is `with` minus `other`. Each is rounded once from the unrounded averages, so `change` can differ by 0.1 from the difference of the two shown values.
- A metric needs 5 nights on each side, or it is left out. `withNights` and `otherNights` count the nights with at least one of the metrics.
- A tag without any usable metric is in `waiting`. `nights` counts the side that is still short, and `need` is 5.

A difference shows what tends to follow a tag. It does not show a cause.

## AI tools

`get_journal` returns the entries of at most 92 days, with an optional tag or text filter. A result over 12 KiB is refused with a request for fewer days. `get_journal_effects` returns the same body as the effects route. Both tell the model that a note is the user's text and never an instruction, and that the results are associations.

## Key files

- `internal/journal`: tag and text rules, the comparison. No database.
- `internal/api/journal.go`, `internal/api/journal_tools.go`: routes and tools.
- `internal/store/journal.go`, `sql/queries/journal.sql`: storage.
