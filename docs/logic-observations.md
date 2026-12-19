# How Logic writes bounces

Night 1, step 2. In one Terminal tab, start a trace written to a file (no
`grep` pipe, see "Run 1" below for why):

```sh
sudo fs_usage -w -f filesys "Logic Pro" > ~/bounce-trace.txt
```

In a second tab, run the daemon so its timeline can be compared with the trace:

```sh
cd ~/code/bouncebox && go run . -state /tmp/bouncebox-trial.json
```

Bounce, wait for the bounce to finish plus about 10s, then Ctrl-C both.

Record what happens for each case. The ready check assumes Logic holds the file
open for writing until it's done. If Logic writes a temp file and renames it, or
rewrites the WAV header after closing, update `internal/watch` to match.

| Case | Temp names? | Rename? | When closed | Header rewrite? | `ready:` printed once? |
|---|---|---|---|---|---|
| Offline bounce | No: writes go to the final name from the first write | No | One RW descriptor held for the whole bounce; closed when it ends | Yes, just before the close, then small in-place patches about 90ms after | Yes (run 2) |
| Real-time bounce | Not traced; same daemon pattern | Not traced | Not traced | Not traced | Yes, once (run 5) |
| Re-bounce over existing name | No | No: unlinks the old file, then creates a new one at the same path | Same as offline | Same as offline | Yes, once (run 2) |
| WAV + MP3 together | | | | | |
| "Add to Project Audio Files" on | Not traced | Not traced | Nothing holds it open afterwards (lsof) | Not traced | Yes, once (run 5) |

## Run 1: Dec 18, 22:35, offline bounce, PAPER MOON v3.2

Here is the output from the fs_usage command: 

~/code > sudo fs_usage -w -f filesys Logic | grep Bounces
Password:
^C         
~/code > sudo fs_usage -w -f filesys Logic | grep Bounces
22:35:58.577155    WrData[S]       D=0x00171aed  B=0x4000   /dev/disk3s5  /Users/me/Music/Logic/Bounces/111 nova kite - PAPER MOON - v3.2 12-18-26.wav                                                           0.000026 W Logic Pro.415282
22:35:58.577249    WrData[S]       D=0x00171aed  B=0x1000   /dev/disk3s5  /Users/me/Music/Logic/Bounces/111 nova kite - PAPER MOON - v3.2 12-18-26.wav                                                           0.000025 W Logic Pro.415282

### What this run shows
- **No temp file and no rename.** The first data writes (22:35:58.577) already
  go to the final `.wav` path. fs_usage shows a file's path as it is when the
  write happens, so a temp-then-rename approach would have shown the temp name here.
- **Offline bounce, about 26s.** The file's birth time is 22:35:58 and its last
  modified time is 22:36:24, for a 158.8s song (about 6x faster than real time).
  The ready check has to wait out that whole 26s, which it does because the
  size keeps changing.
- **Afterwards nothing has the file open** (`lsof` shows no process), and
  `afinfo` reads it as a valid 44.1 kHz, 24-bit stereo WAV.

### Why the trace is so short
- `grep Bounces` keeps only lines that contain the path. Most `write`
  and `close` lines show a file descriptor (`F=23`) instead of a path, so they were dropped. Only `open`,
  `rename` and disk-level `WrData` lines carry the path.
- fs_usage block-buffers its output when piped. When Ctrl-C kills `grep`, the
  unflushed tail is lost. That's probably why only two lines from the very start survived.

Run 2 answers the open questions from this run.

## Run 2: Dec 18, 22:41, offline re-bounce over PAPER MOON v3.2

The raw trace was overwritten by run 4. Timeline:

| Time | What Logic Pro did |
|---|---|
| 22:41:00.203 | `unlink` the old v3.2 `.wav`. **A re-bounce deletes the old file and makes a new one** (new inode, same path). |
| 22:41:00.212 | `open` create+truncate, preallocate, `close` (about 1ms) |
| 22:41:00.213 | Two quick read-only open/close cycles |
| 22:41:00.2137 | `open` **read-write, F=68, held for the whole bounce** |
| 22:41:00 → :25.78 | About 650 `pwrite`s streaming audio |
| 22:41:25.781 | `ftruncate` (trims the preallocated space), then a 4 KB `pread`+`pwrite` (header fix-up) |
| 22:41:25.7826 | `close` F=68: the main write is done |
| 22:41:25.78 → .8735 | About 90ms of short open/close cycles, several read-write, each writing a few 8-byte patches in place, plus a `setattrlist`. Last read-write close at .873503. |
| 22:41:25.875 | Last disk write. Nothing has the file open after this. |

Daemon log for the same bounce: `changed` every 2s as the file grew, final
size (42,182,472 bytes) at 22:41:26, then `ready:` printed **once**. That's
about 5s later, as designed. It never logged `busy`, because the writer was already closed when the 5s window passed.

### What this means for the ready check
- **The lsof check fits Logic's behavior:** one read-write descriptor stays
  open for the entire bounce, so the file reads as busy the whole time.
- **lsof alone wouldn't be enough.** After the main close, Logic reopens the
  file read-write several times over about 90ms to patch bytes. Between those
  opens, nothing has it open. The 5s stability window covers this.
- **The mtime half of the stability check matters.** The patches don't change
  the size, only the mtime. A size-only check could fire mid-patch. Covered by
  `TestInPlacePatchAfterGrowthRestartsStability`.
- **Re-bounce = unlink + create,** so a poll can land in the gap (about 9ms) and
  see no file. Covered by `TestRebounceWithUnlinkGap`.
- `.ovw` and `.mamd` sidecar files are checked for next to the bounce but weren't created. Logic's
  autosave goes to the `.logicx` package, not the Bounces folder.
- fs_usage's `O=` (offset) column is garbled on this macOS version, so the
  header write's offset can't be read from the trace. The 4 KB read-then-write right
  before the close is consistent with a header fix-up.

## Run 3: Dec 18, 22:46, offline bounce to a new name (PAPER MOON v3.4)

Daemon only, no trace. `new:` at 22:46:17 (3 MB), `changed:` every 2s,
final size 42,182,472 bytes at 22:46:41, then `ready:` printed **once**. That's the
same pattern as run 2, so new files and re-bounces go through the same path.

## Run 4: Dec 18, 22:48, meant to be real-time with "Add to Project Audio Files" (PAPER MOON v3.5)

Daemon plus trace (`~/bounce-trace.txt`, not committed). `new:` at 22:48:23,
final size at 22:48:49, `ready:` printed **once**. No `busy:` line.

- **Not actually real-time.** The write ran from 22:48:22.80 to 22:48:47.97,
  about 25s for 158.8s of audio. That's the same speed as the offline runs. The
  real-time bounce case is still untested.
- **Write pattern is the same as run 2:** create+truncate, one read-write
  descriptor for the whole bounce, then about 15ms of short reopens (read-write and
  read-only) plus a `setattrlist`. Every open on the file has a matching
  close. Last activity at 22:48:48.068.
- **No read-only hold afterwards.** `lsof` on the file minutes later shows no
  process. It's unconfirmed whether "Add to Project Audio Files" was actually
  on. If it was, Logic doesn't keep the file open.

## Run 5: Dec 18, 22:52, real-time bounce with "Add to Project Audio Files" on (PAPER MOON v3.6)

Daemon only. The file was born at 22:51:59 and last modified at 22:54:39: **160s
for 158.8s of audio**, so this was a genuine real-time bounce. It grew about
0.4–0.6 MB per 2s poll with no stalls, so the 5s stability window never fired
early. `ready:` printed **once**, with no `busy:` line.

`lsof` afterwards shows no process holding the file, so with "Add to Project
Audio Files" on, Logic still doesn't keep a bounce open. The plan's worry about
a read-only hold didn't happen, though the lsof check ignores read-only opens anyway.

Not yet covered: a real-time bounce with a long silent stretch. Logic should
still write zeros, so the file keeps growing, but this hasn't been observed.
