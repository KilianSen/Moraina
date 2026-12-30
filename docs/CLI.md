# Command-line tool

Back to the [README](../README.md).

`moraina-cli` scans from a terminal or over SSH, prints reports and saves
scans the app can open. (It is a separate program because the Windows GUI
cannot write to a console.) It comes with the Windows installer, the
macOS app and the Linux packages, and as its own download (see
[INSTALL.md](INSTALL.md#command-line-tool-only)); or
`go install ./cmd/moraina-cli` from a checkout.

On the PATH (Windows installer option, macOS **Settings › Integration ›
Command line**, Linux packages), `moraina <folder>` opens the app on that
folder, or a new tab in the running one.

```sh
moraina-cli scan --depth 2 --top 10 C:\Users            # aligned table
moraina-cli scan --json --files 20 /home > report.json  # nested JSON
moraina-cli scan --json --flat --depth -1 /data         # one entry per tree node
moraina-cli scan --csv --bom --depth -1 D:\ > disk.csv  # CSV for Excel
ssh nas moraina-cli scan --snapshot - /data > nas.moraina   # open it in Moraina
moraina-cli bench /usr                                  # time the scanner and the app's queries
moraina-cli version
```

Common flags: `--depth N` (-1 = everything), `--top N` per folder,
`--min-size 100MB`, `--files N` largest files, `--mode size|alloc`,
`--snapshot FILE` (save a `.moraina` scan), `--one-file-system=false`,
`--exclude node_modules` (repeatable; names, `*.tmp` patterns or absolute
paths), `--follow-links`, `--read-cloud`, `--method auto|mft|listing`,
`--workers N`, `--quiet`. Run `moraina-cli scan -h` for all.

- Output is streamed, so `--depth -1` works on very large trees.
- In CSV, names and paths starting with `= + - @`, tab or CR get a leading
  `'` so spreadsheets don't run them as formulas; `--bom` adds the UTF-8
  byte order mark Excel needs.
- In the table and progress line, control characters in names are escaped.
- Exit codes: 0 ok, 1 error, 2 usage error, 130 interrupted (a second
  Ctrl-C force-quits), 141 output closed (e.g. piped into `head`).

Saved scans from `moraina-cli` open in the app for viewing only until you
rescan (see [FEATURES.md](FEATURES.md#saved-scans-comparison-and-export)).
