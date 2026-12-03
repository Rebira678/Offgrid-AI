# Soak report (72 hours)

**Status: not yet run on real devices.** This is the template. Fill it in from the run; leave nothing blank, and write "not done" where it is true.

| | Node | Laptop |
|---|---|---|
| Device and OS | | |
| Program version (`offgrid version`) | | |
| Start / end (UTC) | | |
| Writes acknowledged (ledger lines) | | |
| Rounds / failed rounds | | |
| Goroutines: steady / end | | |
| RSS: steady / peak / end | | |
| RSS budget | | |

## Faults injected

| Fault | Node | Laptop |
|---|---|---|
| sync process paused | | |
| sync process killed (-9) | | |
| network cut | | |
| clock moved | | |
| power pulled by hand (times) | | |

## Verdict (paste the full output of `offgrid sync verdict`)

```
```

## Findings

For each surprise: what happened, when (match it to `chaos-*.log`), what was done, and whether it was a bug in Offgrid, in the script, or in the setup.

## Open data-loss bugs

Count: ___. (Must be zero before a pilot user is given the beta.)
