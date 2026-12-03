# Pilot guide

Thank you for trying Offgrid. This guide is for you, the person using it. It takes about 20 minutes to set up and then asks very little of you.

## What Offgrid is, in one paragraph

A task and notes list that works with no internet and keeps itself in step across your devices when they meet. A small model on your own machine can turn plain sentences into tasks, but it only ever *suggests*: nothing it proposes is saved until you accept it. Your data stays on your devices. Offgrid does not send anything anywhere on its own.

## What this pilot is, and is not

- It is a **beta**. It promises upgrades that keep your data and fixes for what you report. It does not promise that nothing will go wrong or that every feature you want exists.
- It has been run for days on the builder's own machines, with network drops, restarts and power cuts simulated and forced. It has **not** yet had weeks of use by anyone else. You are the first.
- **Keep your other system running** for the first two weeks. Use Offgrid beside it, not instead of it, for anything you cannot afford to lose.

## Before you start

You need: a Linux computer (Ubuntu 22.04 or newer, or Debian 12 or newer) and, if you want two devices in step, a second one. A phone can join through the browser app.

1. Install: follow [Install](../site/install.md). Use the release files and verify them (`scripts/verify-release.sh`); it takes two minutes.
2. Set up two devices: [Quickstart](../site/quickstart.md). If you use it for real, ask the person who gave you this for the per-device (membership) setup; the quickstart's shared key is for trying it out.
3. Make a first backup: `offgrid backup create -db YOUR.db`. Put the folder on a different disk or a USB stick.

## What to do day to day

Use it for what you would write down anyway: jobs to do, things you noticed on a site visit, notes. There is nothing you must do on a schedule.

Once a week (two minutes):

```bash
offgrid health -db YOUR.db        # "ok: no alert is firing", or what to read
offgrid backup create -db YOUR.db
```

If `health` names an alert, open the section it points to in the [runbook](../runbook.md). Most have a first step that takes a minute.

## What to expect from the model

It is small and runs on your machine. It will sometimes misread a sentence. That is why it only suggests. If a suggestion is wrong, reject it; that costs nothing and nothing was saved. Tell us about the ones that surprised you.

## Upgrading

Run `offgrid update check` now and then. It tells you if a newer version exists and does nothing else. To upgrade, download and verify the new release, then install it. The first start on the new version makes a safety copy of your database before changing anything.

## If something is wrong

1. Do not delete anything. Do not "start fresh".
2. Run `offgrid health -db YOUR.db`, and read the runbook section it names.
3. If it is not fixed, or you are not sure, [report it](report-a-bug.md). It is always fine to report. A report that turns out to be nothing is still useful.
4. If you think data was lost or changed without your doing it, stop writing on that device, and report it right away with the word **DATA** at the start of the message. This is the one thing we will drop everything for.

## Leaving the pilot

You can stop at any time. Your data is a plain SQLite file and a folder of attachments, and `offgrid api export -db YOUR.db > tasks.csv` writes your tasks to CSV. Nothing is held anywhere else, so there is nothing to delete on our side.

## What we ask in return

A short message at the end of the first week and the second: what you used it for, what annoyed you, what you stopped using. Honest is more useful than kind.
