# uptime-pages

A serverless uptime monitor written in Go. A scheduled GitHub Actions run checks every URL in `sites.txt` concurrently, appends the results to a rolling history, and publishes a static status page to GitHub Pages.

The only dependency is the Go standard library.

## How it works

1. The `pages` workflow runs every 15 minutes.
2. It downloads the previous `history.json` from the live Pages site, so the repo gets no commits on each run.
3. `go run .` checks each site in its own goroutine (10s timeout), keeps the last 7 days of results per site, and renders `index.html` from an embedded template.
4. The output is deployed with `actions/deploy-pages`.

## Run locally

```sh
go run . -sites sites.txt -out site   # writes site/index.html and site/history.json
go test -race ./...
```

Flags: `-keep` (results kept per site, default 672), `-timeout` (default 10s).

## Use it

Fork the repo, edit `sites.txt`, and set **Settings > Pages > Source** to **GitHub Actions**.
