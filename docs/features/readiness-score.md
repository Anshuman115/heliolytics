# Readiness and recovery

`readiness` is the strap's own readiness score of the day, from `ch0049_08`. Heliolytics does not compute a score. It adds the band, the verdict and a comparison of the night's readings with the prior nights. The score is not a clinical assessment or a diagnosis.

The strap score is stored in `strap_readiness`. `ListDays` in `internal/store/metrics_list.go` joins it to the days, and every reader gets it there: the day rows, the recovery baseline, the year trend and compare. The band and the verdict are in `internal/readiness/band.go` and `verdict.go`. The comparison is in `readiness.go`.

## Score, band and verdict

| Score | Band | Verdict |
|---|---|---|
| 88 to 100 | `good` | `Push` |
| 75 to 87 | `good` | `Train` |
| 60 to 74 | `fair` | `Easy` |
| 0 to 59 | `low` | `Rest` |

The status is `scored` when the strap sent an eligible score for the day, and `no_data` otherwise. A day without a score has no band and no verdict. A day with a score and no other readings is still `scored`.

`strapReadiness.holdingBack` names the strap's parts below 60, in the order `hrv`, `skinTemp`, `restingHr`, `breathing`. A part that the strap left unset is not named.

The strap sends 255 for a night without an HRV value. The score and the other parts are still served, and `strapReadiness.sleepHrvMs` is null. An unset or zero resting heart rate, or a zero HRV, has not been seen from the strap, so such a row stays flagged and is not served.

The strap's sleep score has its own band: `good` at 67 or more, `fair` at 34 to 66, `low` at 33 or less.

## Inputs

The nightly values come from the daily row of the same day. The rollup computes them only on a night with enough main sleep. It uses the union of the main sleep sessions of that day, and naps do not count.

- HRV: the mean of the `0x49` RMSSD samples in the sleep union. The comparison uses the natural log of that mean.
- Sleeping heart rate: the lowest five-minute mean of the `0x01` heart rate in the sleep union.
- Respiration: the mean of the `0x38` samples in the sleep union.
- Skin temperature: the mean of the on-wrist temperature samples in the sleep union.
- Sleep: the device sleep score of the longest main sleep session.
- Load: the TRIMP of the day before.

A missing input is null, never zero.

## Baseline and spread

Each baseline component uses the prior values from `[D-60, D-1]`. The target day is not included.

- A baseline needs at least three values in total and at least three values in `[D-28, D-1]`.
- The center is the median. For an even count, it is the mean of the two middle values.
- The personal spread is `1.4826 * median(|value - center|)`.
- The used spread is `max(floor, sqrt((n * personal^2 + 7 * prior^2) / (n + 7)))`.

The prior term makes the spread change smoothly as the night count grows. The spread does not jump on the fourteenth night.

| Component | Prior | Floor |
|---|---|---|
| log HRV | 0.10 | 0.05 |
| Sleeping heart rate | 2.5 bpm | 1.0 |
| Respiration | 0.5 br/min | 0.25 |
| Skin temperature | 0.35 C | 0.15 |

## Components

The components keep this order. `z` is the distance from the center in spreads.

| Component | Compared with |
|---|---|
| `hrv` | The log HRV baseline |
| `hrv_balance` | The log HRV baseline, with the mean log HRV of `[D-6, D]` and half the spread |
| `sleeping_hr` | Its baseline |
| `sleep` | Nothing; only the value is stored |
| `skin_temp` | Its baseline |
| `resp_rate` | Its baseline |
| `load` | Nothing; the value is the TRIMP of the day before, and `n` counts the valid days in `[D-28, D-1]` |

HRV balance needs at least three valid nights in the seven-day window and a valid HRV baseline. `baselineNights` is the number of prior nights in the HRV baseline.

## Training load

TRIMP is a daily Banister-style sum over the distinct canonical `0x01` minutes:

```text
age      = completed calendar years at the IST day
HRmax    = 208 - 0.7 * age
HRrest   = median prior resting HR, else the day's own
r        = clamp((HR - HRrest) / (HRmax - HRrest), 0, 1)
trimp    = sum of a * r * exp(b * r) for each minute with r >= 0.30
```

For male, `(a, b)` is `(0.64, 1.92)`. For female, it is `(0.86, 1.67)`. A February 29 birthday counts on March 1 in years that are not leap years.

TRIMP is null when one of these is true:

- The birth date, sex or resting heart rate is missing.
- The heart rate reserve is not positive.
- The day has fewer than 720 distinct `0x01` minutes.

A covered day whose minutes are all below the 0.30 threshold reports exactly 0. `0x46` heart rate never counts.

## Persistence and recomputation

The comparison runs after the daily aggregates and the load, inside the ingest, profile and rebuild transactions.

- Only days with measurements get a stored row. A day with only a strap score is served with null readings and no components.
- The stored comparison has every component, the flags and `baselineNights`. The temperature deviation has its own column.
- A change to the birth date or sex, including a clear, recomputes every stored load and comparison. A change to the name, height or weight does not.
- The rollup recomputes from the earliest affected day through today or the latest supported day. A change to an older night therefore also refreshes the later resting heart rate baselines.

The column `daily_metrics.readiness` is not used. It can hold old values.

## Flags

The flags appear in this order:

1. `missing:<component>` for each absent input, in component order.
2. `baseline_stale:<component>` for each present input without a usable baseline. For `load` it means fewer than 14 valid days in `[D-28, D-1]`.
3. `temp_high` at `z >= 2`, or `temp_low` at `z <= -2`.
4. `load_spike` when all seven acute days and at least 14 days of the last 28 are valid and `mean7 / max(mean28, 10) >= 1.5`.

`load_spike` compares the recent strain only. It does not predict injury.

## Limitations

The strap's formula is not published. The band and verdict limits, the priors and the floors are Heliolytics choices and are not validated medicine. If you change a prior or a floor, replay a test database into a fresh target and compare the results.

A temperature sample is on wrist when it is unflagged, within 0 to 50 C, and a usable `0x01` activity minute exists in the same minute with the device's off-wrist flag clear. Blank, flagged, off-wrist or missing activity gives off wrist. A valid heart rate is not required.
