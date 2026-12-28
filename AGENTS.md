# Repository guide

## Where to make changes

- The default Windows entry point is `cmd/nvwin/main_windows.go`. Keep Win32 events, native controls, DirectWrite and Direct2D resources under `cmd/nvwin/`.
- Keep Linux and the Windows Ebitengine fallback in the root package. Startup begins in `startup.go`. The image manager in `image.go` owns Ebitengine textures.
- Put book-mode and navigation rules in `navlogic/`. Use `internal/viewer/` for the event-driven session, loader, UI-independent actions and placement. The root adapter lives in `game_navigation.go`.
- Put file enumeration, archive readers and sorting in `internal/collection/` and image codecs in `internal/imgdecode/`. The Ebitengine `SortStrategy` adapter lives in `sort_strategy.go`.
- Change shared bindings and validation in `internal/actions/`, Win32 aliases and the controls list in `cmd/nvwin/actions_windows.go`, and Ebitengine dispatch in `actions.go`. Shared settings, persistence and editor bounds live in `internal/config/`.

See the [README](README.md) for controls and configuration, [Build and test](docs/build.md) for dependencies and checks, and [Architecture](docs/architecture.md) for subsystem details. Run `make help` to list targets.

## Choosing checks

- `make test-pure` tests all shared packages without CGO or a display. The IPC tests use local sockets. Untagged Go commands select the Go decoders.
- `make test`, `make vet` and `make lint` check the host with CGO and `native_decode`. Root tests require a display for Ebitengine, including `make test-root-pure`. `make test-gui` selects GUI tests.
- `make check-windows` runs Windows vet and lint from Linux or WSL. Repeat with `WINDOWS_ARCH=arm64`. `make test-windows` executes tests from WSL on a matching Windows desktop. Windows targets can fetch missing native dependencies.
- `test_images/` holds local, gitignored fixtures. The full decode in `make test-jxl-large` requires `test_images/jpegxltest.jxl` and is skipped by the normal suite because of its memory cost.

## Repository conventions

- Use standard Go tests and prefer table-driven cases. Wrap errors with `%w` when preserving the cause and avoid panics in application code.
- Use the configured approval policy for routine network reads. Obtain user
  authorization before destructive actions, publishing changes, or sending
  private data externally. Honor authorization already given for the task.
- Keep secrets and generated binaries out of commits. Prefer Git LFS for assets over 10 MB.
- Write commit messages in English using Conventional Commits.
