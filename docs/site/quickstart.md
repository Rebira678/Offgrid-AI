# Quickstart: a synced pair

Goal: two copies of the task list, on two devices, that edit apart and end up identical. About 30 minutes the first time, most of it installing.

Before you start, [install](install.md) Offgrid and make sure `offgrid version` works. Then you need a key file, which both devices must hold. Make one and copy it to the other device by a channel you trust (a USB stick is fine):

```bash
openssl rand -hex 32 > sync.key
chmod 600 sync.key
```

> This shared key is the quick way to try Offgrid on a network you trust. It says "one of us" rather than which device, and traffic is not encrypted. For real use, set up a membership with per-device keys: see [running a node](../operations.md) and the [security model](security.md).

This page is tested: every command in the blocks below is run by the test suite on one machine (both "devices" are two folders and the address is local), with the shell lines for variables filled in. On two real devices only the addresses change.

In the blocks, these stand for things you fill in yourself, and a line that starts with `# expect:` shows text you should see in the output (it is not something to type):

| Write | Meaning |
|---|---|
| `$A` | the database file on device A, for example `/home/you/offgrid-a.db` |
| `$B` | the database file on device B |
| `$KEY` | the key file, `sync.key` |
| `$PEER` | where A is listening, for example `http://192.168.1.20:7878` |

A trailing `&` means "leave this running in its own terminal".

## 1. Make a task on device A and start serving it

On device A (use `-addr 0.0.0.0:7878` instead of `127.0.0.1:7878` to be reachable from the other device):

```offgrid-test
offgrid exec -db $A '{"intent":"create_task","title":"Check pump 4","site":"4","priority":"high"}'
# expect: Created T1
offgrid sync serve -create -db $A -addr 127.0.0.1:7878 -key-file $KEY &
# expect: serving on
```

## 2. Pull it onto device B

On device B, replace `$PEER` with `http://ADDRESS_OF_A:7878`:

```offgrid-test
offgrid sync once -create -db $B -peer $PEER -key-file $KEY
# expect: pulled 1
offgrid exec -db $B '{"intent":"list_tasks"}'
# expect: Check pump 4
```

`-create` makes a brand new replica on B. You only use it the first time; a mistyped path without it is an error, on purpose.

## 3. Edit apart, then meet again

Now change things on each device with no connection between them. B starts work on the task and adds one of its own:

```offgrid-test
offgrid exec -db $B '{"intent":"update_task","task_ref":"T1","status":"in_progress"}' '{"intent":"create_task","title":"Order filter","site":"4"}'
# expect: 2 accepted
```

Sync B with A. This sends B's edits to A and brings A's to B:

```offgrid-test
offgrid sync once -db $B -peer $PEER -key-file $KEY
# expect: state hash
offgrid exec -db $A '{"intent":"list_tasks"}'
# expect: Order filter
```

## 4. Check that they agree

```offgrid-test
offgrid store info -db $A
# expect: ops in the log     3
offgrid store info -db $B
# expect: ops in the log     3
```

The two `state hash` lines must be identical. If the ops match and the hashes do not, that is a bug: see [troubleshooting](troubleshooting.md).

## What you just did not need

No server in the middle, no account, no internet. If you stop the sync and keep editing on both sides, nothing is lost: you sync again later. To keep syncing on its own, use `offgrid sync run -db FILE -peer URL -key-file FILE`; it backs off while the other device is away.

## Where next

- Keep it running and backed up: [running a node](../operations.md).
- Watch it: [observability](../observability.md).
- Use it from a phone: `offgrid phone` (see the project README).
