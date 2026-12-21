# Running bouncebox under launchd

## Install
```sh
cp config.example.yaml ~/Library/Application\ Support/bouncebox/config.yaml   # then edit it
scripts/launchd.sh install     # build, install the LaunchAgent, start it
scripts/launchd.sh status      # launchd state, pid, last exit code, end of the log
tail -f ~/Library/Logs/bouncebox.log
scripts/launchd.sh uninstall   # stop; keeps state, config, catalog and log
```
Run `install` again after changing the code: it rebuilds and restarts.

- Binary: `~/Library/Application Support/bouncebox/bin/bouncebox`. The path is fixed because macOS privacy
  grants are tied to the binary.
- Plist: `~/Library/LaunchAgents/local.bouncebox.plist`, from `scripts/local.bouncebox.plist`. RunAtLoad and
  KeepAlive are on. A fatal startup error (no config, S3 catalog unreadable) restarts at most every 30s.
  `ProcessType` is `Standard`, because launchd's default throttles CPU and I/O, which would slow afconvert.
- Log: `~/Library/Logs/bouncebox.log` holds stderr (timestamped logs) and stdout (`ready:` lines). It isn't
  rotated. Volume is low: a few lines per bounce, a repeated scan error is logged once, and retries back off.
- The first run baselines the folder: the existing bounces are marked seen and never uploaded.

## Verified (Dec 19)
The same binary ran as a launchd agent, with scratch state and no S3 or ntfy:
- It listed the 37 files in `~/Music/Logic/Bounces` with **no privacy prompt and no Full Disk Access**.
- A real WAV copied in under a fake name: lsof, afinfo and afconvert all worked under launchd's environment.
  It was done about 19s after the copy, the same as from a terminal.

If a future macOS blocks the folder, the daemon logs `macOS won't let bouncebox read …` with the binary path
to add under Full Disk Access. A rebuild changes the binary's signature, so the grant may need redoing.

## Manual tests (need the real Mac and phone)
Do these with the daemon installed, `tail -f` on the log, and the state query from CLAUDE.md in another tab.

1. **Bounce while stopped.** `launchctl bootout gui/$(id -u)/local.bouncebox`, bounce in Logic, then
   `scripts/launchd.sh install`. Expect `new:` → `uploaded` → `notified` → `ready:` within about 10s of starting.
   _(Passed Dec 21, when the 10s twin window was still on: delivered 20s after the daemon started watching.)_
2. **Wi-Fi off.** Turn Wi-Fi off, then bounce. Expect `… (attempt 1, retrying in 30s)`, then 1m, 2m, …
   Turn Wi-Fi on. The next retry finishes it. There's no network-change trigger, so this can take up to
   5 minutes (the longest wait between tries). _(Dec 19: a real outage was retried and delivered. Passed Dec 21: two failed tries, then delivered.)_
3. **Sleep with a queued bounce.** Wi-Fi off, bounce, wait for one failed attempt, Wi-Fi on, then sleep the
   Mac for more than 2 minutes. On wake, expect `woke after …: retrying 1 bounce now`.
   That first retry may fail because Wi-Fi hasn't reconnected yet. The wake also starts the backoff over, so the
   next try comes 30s later, not after the backoff it had already built up.
   _(Dec 21: skipped by choice. The bounce went out before the Mac slept, so the wake retry is still unseen.)_
4. **Sleep mid-upload.** Hard to time by hand, since an upload takes about a second. Test 3 covers the same
   recovery path. The S3 key is saved before the upload, so a cut-off upload is retried to the same key.
5. **Reboot with a pending item.** Wi-Fi off, bounce, wait for a failed attempt, reboot. After login, expect
   `retry queue: 1 bounce left from the last run`, and delivery once Wi-Fi is up. _(Passed Dec 21: delivered about 35s after
   the daemon started, though S3 was unreachable at first.)_
6. **Crash recovery.** `kill -9` the pid from `status`. launchd restarts it, and the queue carries on.
