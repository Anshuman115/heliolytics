# Readiness and recovery

Readiness is a Heliolytics score. It uses nightly vitals and the training load of the day before. It is not a clinical assessment, a diagnosis or a copy of a vendor score. The math is in `internal/readiness/readiness.go`. The inputs and the load come from `internal/rollup`.

## Output model

Each supported day stores one explanation. It has a status, the components in a fixed order, the flags and `baselineNights`.

| Status | Meaning | Score |
|---|---|---|
| `scored` | The HRV baseline is valid and has at least 14 prior nights | 0 to 100 |
| `calibrating` | The HRV baseline is valid and has fewer than 14 prior nights | null |
| `no_baseline` | Tonight's HRV exists, but its baseline does not | null |
| `no_data` | Tonight's HRV is missing | null |

The band is for display only: `good` at 67 or more, `fair` at 34 to 66, `low` at 33 or less. A missing score has no band.

## Inputs

The nightly values come from the daily row of the same day. The rollup computes them only on a night with enough main sleep. It uses the union of the main sleep sessions of that day, and naps do not count.

- HRV: the mean of the `0x49` RMSSD samples in the sleep union. Readiness uses the natural log of that mean.
- Sleeping heart rate: the lowest five-minute mean of the `0x01` heart rate in the sleep union.
- Respiration: the mean of the `0x38` samples in the sleep union.
- Skin temperature: the mean of the on-wrist temperature samples in the sleep union.
- Sleep: the device sleep score of the longest main sleep session.
- Load: the TRIMP of the day before.

A missing input is null, never zero. The score can be computed when the load and other optional components are missing.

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

## Components and weights

The components, in order, with their base weights:

| Component | Weight | Sub-score |
|---|---|---|
| `hrv` | 0.30 | `clamp(50 + 25z, 0, 100)` |
| `hrv_balance` | 0.15 | The same formula, with the mean log HRV of `[D-6, D]` and half the HRV spread |
| `sleeping_hr` | 0.20 | `clamp(50 - 25z, 0, 100)` |
| `sleep` | 0.15 | `clamp(sleep_score, 0, 100)` |
| `skin_temp` | 0.10 | `clamp(50 - 25 * max(0, abs(z) - 1), 0, 50)` |
| `resp_rate` | 0.05 | `clamp(50 - 25z, 0, 100)` |
| `load` | 0.05 | `clamp(50 - 25 * (ratio - 1), 0, 75)` |

A higher HRV never lowers the HRV sub-score. The sub-score reaches 100 at two standard deviations above the center. The score has no high-HRV penalty. The sleep score is used as the device reports it.

HRV balance needs at least three valid nights in the seven-day window and a valid HRV baseline. Load uses `ratio = trimp(D-1) / max(chronic_mean, 10)`. The chronic mean needs at least 14 valid daily TRIMP values in `[D-28, D-1]`. A recorded day with zero load is valid, and it gets the cap of 75.

The weights of the present components are scaled to sum to 1, so the stored points sum to the raw score. In the `no_data` and `no_baseline` states, the available components still show their values and scaled weights. The top-level score and raw value stay null.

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

Readiness runs after the daily aggregates and the load, inside the ingest, profile and rebuild transactions.

- Only supported days get rows. A gap or a removed day is a missing input and is never stored as a `no_data` row.
- The stored explanation always has the status, every component, the flags, `baselineNights` and the temperature deviation.
- A change to the birth date or sex, including a clear, recomputes every stored load and readiness value. A change to the name, height or weight does not.
- The rollup recomputes from the earliest affected day through today or the latest supported day. A change to an older night therefore also refreshes the later resting heart rate baselines.

## Flags

The flags appear in this order:

1. `missing:<component>` for each absent input, in component order.
2. `baseline_stale:<component>` for each present input without a usable baseline.
3. `temp_high` at `z >= 2`, or `temp_low` at `z <= -2`.
4. `load_spike` when all seven acute days and the chronic baseline are valid and `mean7 / max(chronic, 10) >= 1.5`.
5. `low_coverage` when the base weights of the scored components sum to less than 0.70.

`load_spike` compares the recent strain only. It does not predict injury.

## Limitations

The weights, priors, thresholds, prior strength, bands and coverage floor are Heliolytics choices. They are not validated medicine, and no universal industry formula exists. If you change one of them, replay a test database into a fresh target and compare the results.

A temperature sample is on wrist when it is unflagged, within 0 to 50 C, and a usable `0x01` activity minute exists in the same minute with the device's off-wrist flag clear. Blank, flagged, off-wrist or missing activity gives off wrist. A valid heart rate is not required.
