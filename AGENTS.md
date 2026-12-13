# Repository guide

## Where to make changes

- Keep the Ebiten application in the root package. Startup begins in `startup.go`.
- Put book-mode and navigation rules in `navlogic/`. Adapt game state and apply the resulting display plan in `game_navigation.go`.
- Put file and byte decoding in `internal/imgdecode/`. The image manager in `image.go` handles loading, caching, and Ebiten textures.
- Change default keyboard and mouse bindings in `actionDefinitions` in `actions.go`. The same catalog supplies the Help panel.
- The `SortStrategy` interface and its implementations live in `sort_strategy.go`.

See the [architecture notes](docs/architecture.md) for subsystem details and the [README](README.md) for build requirements, controls, and configuration. Run `make help` to list targets.

## Choosing checks

- Use `make test`, `make vet`, and `make lint` for the application configuration. These targets enable CGO and `native_decode`. Untagged Go commands use the registered Go decoders.
- `make test-pure` runs the headless navigation tests. All root-package tests need a display where Ebiten can initialize, including the logic-only `make test-root-pure` subset. `make test-gui` selects the GUI tests.
- `test_images/` holds local, gitignored fixtures. The full decode in `make test-jxl-large` requires `test_images/jpegxltest.jxl` and is skipped by the normal suite because of its memory cost.

## Repository conventions

- Use standard Go tests and prefer table-driven cases. Wrap errors with `%w` when preserving the cause and avoid panics in application code.
- Use the configured approval policy for routine network reads. Obtain user
  authorization before destructive actions, publishing changes, or sending
  private data externally. Honor authorization already given for the task.
- Keep secrets and generated binaries out of commits. Prefer Git LFS for assets over 10 MB.
- Write commit messages in English using Conventional Commits.
