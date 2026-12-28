<div align="center">

[Home](README.md) · [Installation](docs/USAGE.md#3-installing-birdy-ng) · [User guide](docs/USAGE.md) · [Features](docs/FEATURES.md) · [Labs](docs/LABS.md) · [Secure deployment](docs/SECURITY.md)

</div>

# Contributing to birdy-ng

Thanks for your interest. birdy-ng is a personal project released in the hope it is useful to
someone else. Issues and pull requests are welcome, and as the README says, may be ignored
or declined. Please read this first so we don't waste each other's time.

## Before you start

birdy-ng is **deliberately opinionated**. In Native mode it renders what its author believes is
good practice (default-deny on export, bogon filtering, large-community
origin tagging, enforce-first-AS, next-hop-self on iBGP, RPKI invalid drop) and will refuse to
render a config it thinks is a route leak. Adaptive mode edits a hand-written `bird.conf` and leaves
those decisions to its owner. The scope stays tight: BIRD on one router, done well. A central panel
can show other instances and apply their changes, but there is no shared configuration for several
routers and no interface management.

If your change adds a knob, a dependency, or surface area, **open an issue first** and describe
the use case. A small, focused change that fits the existing grain is far more likely to land
than a large one that broadens the project's scope. If you disagree with the opinions,
hand-writing `bird.conf` is a perfectly good way to run a router. See [LICENSE](LICENSE) for
usage and distribution terms.

## Development

Requires Go 1.26+. There is no frontend build step: the UI is server-rendered `html/template`
with `go:embed` and a little vanilla JavaScript, and there will not be a node toolchain.

```sh
go test -race ./...    # the whole suite, under the race detector
gofmt -l .             # must print nothing
go vet ./...           # must pass
golangci-lint run      # if you have it installed; CI runs it
govulncheck ./...      # known-vulnerability scan; CI runs it
```

Before opening a PR, make sure `gofmt`, `go vet`, `golangci-lint`, `go test -race ./...` and
`govulncheck ./...` all pass. CI runs exactly these and will reject a red build.

Cross-compile to try it on a router (static binary, no cgo):

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o birdy ./cmd/birdy
```

## House conventions

- **Comments explain *why*, not *what*.** birdy-ng's comments carry the reasoning behind a decision;
  match that. Don't add comments that restate the next line.
- **Keep the dependency list short.** The whole point is a single static binary; a new dependency
  needs a strong justification.
- **Validate at the model boundary.** Anything interpolated into `bird.conf` (peer names, prefixes,
  IRR objects) is validated in the store, not escaped downstream.
- **Never log or render secrets.** Session passwords are masked everywhere they could reach a browser
  or a chat webhook.
- **Tests come with behavior changes.** The store and web layers have good coverage; keep it that way.

## Pull requests

- Branch from `ng`, keep the PR focused, and write a clear description of the problem and the fix.
- One logical change per PR. Unrelated cleanups are welcome but as separate PRs.
- Contributions are accepted only under the [Contributor License Agreement](#contributor-license-agreement)
  below. The checkbox in the pull request template confirms it.

## Contributor License Agreement

By submitting a pull request or otherwise contributing code, documentation or other material
("your contribution") to birdy-ng, you agree to the following terms with Matthias Fehl (valcryst),
the project maintainer ("the maintainer"):

1. **Copyright license.** You grant the maintainer a perpetual, worldwide, non-exclusive,
   royalty-free, irrevocable, sublicensable and transferable license to use, reproduce, modify,
   distribute, publicly display and perform your contribution and works based on it, and to
   license them under any terms, including proprietary and commercial licenses.
2. **Patent license.** You grant the maintainer and every recipient of software distributed by the
   maintainer a perpetual, worldwide, non-exclusive, royalty-free, irrevocable patent license to
   make, use, sell, offer for sale, import and otherwise transfer your contribution, alone or
   combined with the software it was submitted to. The license covers the patent claims you can
   license that your contribution infringes.
3. **Your rights.** You confirm that your contribution is your own original work and that you are
   legally entitled to grant these licenses. If your employer has rights in what you create, you
   confirm it has allowed you to contribute under these terms. If parts of your contribution come
   from someone else, you name the source and its license in the pull request.
4. **No obligation.** The maintainer does not have to use your contribution. You keep your
   copyright and may use your contribution in any other way. You provide it as is, without
   warranty.

## Security

Please do **not** file security issues in public. See [SECURITY.md](SECURITY.md).
