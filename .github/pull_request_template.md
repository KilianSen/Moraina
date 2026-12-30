<!-- Pull requests go into staging; master only takes release merges. -->

## What and why

## Checklist

- [ ] Targets `staging`
- [ ] Tests and linters pass (the lefthook hooks run them: `go tool lefthook install`)
- [ ] `frontend/bindings` regenerated and committed if the Go API changed
