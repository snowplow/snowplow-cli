# What this repo is
`snowplow-cli` is the official command-line interface for Snowplow CDI. It is the eventual home for *all* Snowplow CLI tooling. Its core is a git-based workflow for tracking design: data structures and data products (with their event specs and source apps) live as local YAML/JSON files that the CLI downloads, generates, validates, diffs against what is in Console, and publishes or syncs back. It can also send events to a collector for testing purposes.

# Terminology
"Data products" and "tracking plans" are the same thing. The product renamed data products to tracking plans, but the CLI still uses the old name in everything except prose (`data-products` / `dp` commands, flag names, `DataProduct` types, file formats). User-facing help text says "tracking plan".

# Non-obvious packages
- `internal/auth/device/` holds the browser sign-in itself: the OAuth device flow, the organization picker and the `Session` it returns. `internal/setup/` (`setup`) and `internal/login/` (`login`) are each one top-level function over it, one saving an API key and the other a login. `internal/wizard/` holds the `signals setup` internals.
- `internal/changes/` is change tracking for `ds publish`; `internal/amend/` edits files in place.
- `internal/auth/` holds the Console login saved by `login` (`~/.config/snowplow/login.json`), its lock file and the token refresh. Snowtype reads and writes the same file, so its format is a contract between the two repos. It must not import `internal/console`, which imports it: that is why the device flow sits in the `device` subpackage.

# Conventions
**CLI framework:** Cobra + Viper for config. New top-level command families live under their own subpackage in `cmd/`. Each family exposes one exported `*cobra.Command` and is registered in `cmd/root.go`. Leaf commands sit in sibling files in the same package.

**License header:** Every Go source file starts with the Snowplow Limited Use License Agreement v1.0 header. The `goheader` linter fails on a file without it; the template is in `.golangci.yml`. Copy the header from an existing file. Don't rely on `golangci-lint run --fix` for it: it corrupts some headers.

**Config precedence (highest → lowest):** CLI flags → env vars (`SNOWPLOW_CONSOLE_*`) → `.env` file → YAML at `~/.config/snowplow/snowplow.yml` (or platform equivalent). Console credentials (`org-id`, `api-key-id`, `api-key`) are required for any command that hits Console, unless a login saved by `snowplow-cli login` stands in for the API key — initialize them in a command's `PersistentPreRunE` via `config.InitConsoleConfig(cmd)` and register flags with `config.InitConsoleFlags(cmd)` (see `cmd/dp/data_products.go`).

**Signals config is separate:** `signals setup` / `signals status` use `SNOWPLOW_SIGNALS_*` values in the project's `.env` (`internal/wizard/verify.go`), not `internal/config`. The names deliberately don't overlap with `SNOWPLOW_CONSOLE_*`, so neither picks up the other's key.

**Help text is documentation:** The hidden `generate-docs` command (`cmd/docs.go`) builds the markdown command reference from the Cobra tree, so `Short` / `Long` / `Example` strings and flag descriptions are user-facing copy.

**File formats:** The JSON schemas in `internal/validation/schema/` define the data structure, data product and source app file formats. Generated files link to them, and the data product and source app schemas are embedded for local validation. When changing a file format or the types in `internal/model`, update the matching schema.

**Logging:** Use `slog` via `internal/logging`. Don't write to stdout/stderr directly from command code. Respect `--debug`, `--quiet`, `--silent`, `--json-output` — these are persistent root flags and `snplog.InitLogging(cmd)` wires them up.

**Exit codes:** Cobra returns non-zero on error. Don't call `os.Exit` from leaf command logic; return an error from `RunE`.

**Comments:** No new code comments unless the user asks for them.

# Build, test, lint

```bash
go build ./...
go test ./...
go vet ./...
golangci-lint run        # config in .golangci.yml
```

Run all four after every code change and fix what they report before you call the change done. CI runs the tests (`.github/workflows/ci.yaml`) and the linter (`.github/workflows/golangci-lint.yml`) on every PR, and a PR that fails either won't be merged.

**Mutation testing:** After writing or changing ANY test, load the [mutation-testing](.claude/skills/mutation-testing/SKILL.md) skill before you call the test work done. It runs Gremlins on the lines the branch changed and tells you when a run can be skipped. It is not part of CI, so running it is on the PR author.

**Dependency updates:** A dependency update covers `go.mod`, the action versions in `.github/workflows/` and the Snowplow Micro version that `events sandbox start` runs: `microVersion` in `internal/micro/container.go`. CI doesn't start Micro, so after changing that version run `SNOWPLOW_CLI_DOCKER_TESTS=1 go test ./internal/micro/` with Docker running.

The release pipeline is GitHub Actions and publishes to GitHub Releases, Homebrew (`snowplow/taps`), and npm (`@snowplow/snowplow-cli` via `npm/`). Release steps and known issues are in `RELEASING.md`.

# Updating the documentation

The CLI docs live in the `snowplow/documentation` repo.

**Update the docs after each release, not with each change.** The docs describe the released CLI, so they change once a release with customer-facing changes is out: any change to commands, flags, defaults, help text, file formats, config or output that a user can see. In a feature PR, only get the help text right.

The command reference (`reference/index.md`) is generated. Never edit it by hand: fix the help text or `cmd/docs.go` instead, then regenerate.

```bash
git checkout vX.Y.Z                               # generate from the released tag
go run . generate-docs /tmp/snowplow-cli-docs     # wipes the output dir, writes index.md
cp /tmp/snowplow-cli-docs/index.md ../documentation/docs/api-reference/snowplow-cli/reference/index.md
git -C ../documentation diff                      # should show only what the release changed and the date
```

If the diff shows anything unrelated, the published page was hand-edited or the generator has drifted. Fix it in this repo so the next run is clean.

The other pages in that folder (`index.md`, `data-structures/`, `tracking-plans/`, `send-events/`) are hand-written how-to guides. Check whether they mention what the release changed and update them too. A new command family usually needs a new how-to page.

# Working with this codebase

- **Look at neighbours first.** When adding a leaf command, copy the pattern from a similar one in `cmd/dp/` or `cmd/ds/` — flag setup, `PersistentPreRunE`, error wrapping, and logging all have an established style.
- **Don't invent new config keys.** If you need a new credential or endpoint, add it to `internal/config` and `env.example` so all three input methods stay in sync.
- **Console API calls go through `internal/console`.** Don't reach for `net/http` directly from command code.
- **Keep `cmd/` thin.** It should be argument parsing, flag wiring, and a call into `internal/`. Business logic belongs in `internal/`.
- **Tests live next to the code** (`*_test.go`). `internal/testdata/` holds fixtures.
