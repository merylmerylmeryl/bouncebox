# How Logic writes bounces

Night 1, step 2. Bounce a song while running:

```sh
sudo fs_usage -w -f filesys Logic | grep Bounces
```

Record what happens for each case. The ready check assumes Logic holds the file
open for writing until it's done. If Logic writes a temp file and renames it, or
rewrites the WAV header after closing, update `internal/watch` to match.

| Case | Temp names? | Rename? | When closed | Header rewrite? | `ready:` printed once? |
|---|---|---|---|---|---|
| Offline bounce | | | | | |
| Real-time bounce (long song) | | | | | |
| Re-bounce over existing name | | | | | |
| WAV + MP3 together | | | | | |
| "Add to Project Audio Files" on | | | | | |

Notes:
