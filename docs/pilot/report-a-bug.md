# How to report a bug

You do not need to understand what went wrong. Send what happened, in your words, plus the bundle below.

## 1. Say what happened

Write three short things:

1. **What you did** (the last thing before it went wrong).
2. **What you expected.**
3. **What happened instead**, including any message on the screen, copied exactly if you can.

Add the time it happened, roughly, and which device (laptop, node, phone).

If you think **data was lost, changed, or showed up twice**, start your message with **DATA**. Stop writing on that device until we reply. Do not run a restore.

## 2. Make a support bundle

```bash
offgrid diag -db YOUR.db
```

It writes `offgrid-diag-<time>.zip`. **Unzip it and look before you send it.** It is built so that it holds no task text, no names, no notes, no keys and no webhook addresses: only counts, versions, file sizes, the checks that `offgrid doctor` ran, and the names (never the values) of settings in your environment. If anything in it surprises you, tell us, and do not send it. A bundle that includes something it should not is a bug we want to fix first.

What the bundle contains is listed in [what data is collected](data-collected.md).

## 3. Send both

Open an issue on the project's repository, or send both to the person who gave you the pilot. Attach the zip.

## What happens next

You will get an answer within two working days. The first reply says either "I can see it" or "I need X". We will not ask you to run something that could lose data, and any fix that touches your data will be tried on a copy first.

## Things worth reporting even if small

- Anything that took you more than two minutes to work out.
- A wording that confused you.
- A suggestion from the model that was wrong in an interesting way.
- A moment you did not trust it.
