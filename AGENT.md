# qgrep — Yapay Zekâ Kullanım Rehberi (AGENT.md)

Bu dosya, qgrep'i bir görevde kullanacak veya değerlendirecek yapay zekâ
ajanı için kısa bir kılavuzdur. (Türkçe/İngilizce — ajan her ikisini de anlar.)

## What qgrep is
A fast command-line tool to **search** files/code AND **replace** matches in one
step, with machine-readable JSON output. Unlike grep/ripgrep, qgrep can also
edit files (preview as a diff, then write with backup).

## Basic invocation
```
qgrep [flags] <pattern> [folder]      # folder defaults to "."
```

## Recommended for agents: always use -json
```
qgrep -json "<pattern>" <folder>
```
Returns:
```json
{
  "pattern": "...",
  "summary": { "files_searched": N, "files_matched": N, "matches": N, "elapsed_ms": N },
  "results": [
    { "path": "rel/path", "matches": [
        { "line": 12, "col": 4, "end": 8, "match": "TODO", "text": "full line text" }
    ] }
  ]
}
```
Read `summary` for totals; read `results[].matches[]` for exact locations.

## Search options
- `-i`            case-insensitive
- `-F`            fixed string (treat pattern literally, no regex)
- `-word`         whole-word matches only
- `-C n`          n lines of context before+after
- `-ext go,py`    restrict to file extensions
- `-l`            list matching file paths only
- `-count`        print only the total match count
- `-a`            include normally-ignored dirs (.git, node_modules, ...)

By default qgrep skips heavy dirs (.git, node_modules, vendor, dist, build,
target, __pycache__, .venv, ...) and hidden files. Use `-a` to include them.

## Replace (qgrep's key advantage over ripgrep)
Preview (no file change) — returns old/new per match:
```
qgrep -json -replace "<new>" "<old>" <folder>
```
Apply changes to disk, with a .bak backup:
```
qgrep -replace "<new>" -w -backup "<old>" <folder>
```
Regex capture groups work: `-replace 'fn($1)' 'old\((.*)\)'`.
In JSON replace output, each match has `old` and `new`; `summary.replaced` is
the total number of replacements.

## Exit codes (for scripting)
- 0 = at least one match found
- 1 = no matches
- 2 = error (bad pattern, etc.)

## Pipe / stdin
qgrep reads stdin when piped:
```
cat file.txt | qgrep -json TODO
```

## Typical agent workflows
- "Find all X": `qgrep -json "X" .`
- "Where is function foo defined": `qgrep -json -word "func foo" .`
- "Rename X to Y across the repo and show me the diff first":
  `qgrep -json -replace "Y" "X" .`  → review old/new → then add `-w -backup`.
- "How many TODOs remain": `qgrep -count TODO .`
