# Repository Guidelines

## Project Structure & Module Organization

This is a Go desktop app for downloading and managing Minecraft mods. The app entry points are `main.go`, `app.go`, and `ui_giu.go`. Domain packages are split by responsibility: `configs/` loads TOML and environment configuration, `providers/` integrates Modrinth and CurseForge services, `downloader/` handles file downloads, `minecraft/` parses versions and mod metadata, `database/` stores cached data in BuntDB, and `global/`, `events/`, `logging/`, and `structs/` hold shared state, messages, logging, and DTOs. Tests live beside source files as `*_test.go`. Fonts are in `fonts/`. `lib-src/cimgui-go` and `lib-src/giu` are local replacements/submodules for GUI dependencies; avoid editing them unless you are intentionally patching those libraries.

## Build, Test, and Development Commands

- `go run .` starts the desktop app from the repository root.
- `go build .` builds the `mod-downloader` binary.
- `go test ./...` runs all tests in the main module, including package tests.
- `go test ./minecraft -run TestName` runs a focused test while iterating.
- `gofmt -w .` formats Go files before committing.

The GUI stack requires Go 1.25+, a C/C++ toolchain, and the OpenGL/GLFW dependencies required by giu.

## Coding Style & Naming Conventions

Use standard Go formatting and idioms. Keep package names short, lowercase, and responsibility-based, matching existing directories such as `configs`, `database`, and `minecraft`. Exported names should be PascalCase with useful comments when they form package APIs; unexported helpers should use camelCase. Prefer small package-level functions over broad globals, except where this codebase already centralizes shared app state.

## Testing Guidelines

Use Go's built-in `testing` package. Name tests `TestXxx` and place them next to the code under test, for example `minecraft/modparser_test.go` or `configs/config_test.go`. Add focused tests for parsing, config precedence, database behavior, and download edge cases. Run `go test ./...` before opening a PR; note any skipped network-dependent scenarios in the PR description.

## Commit & Pull Request Guidelines

Recent commit history uses very short messages, but contributors should prefer imperative, descriptive subjects such as `Add Fabric dependency resolution tests`. Keep commits focused and avoid mixing generated binaries, cache files, and source edits. Pull requests should include a short summary, test results, linked issues when applicable, and screenshots or notes for UI changes.

## Security & Configuration Tips

Do not commit personal API keys, `.minecraft` paths, `mods.buntdb`, or local build artifacts. Use `mod-downloader.toml` or environment variables such as `KEYS_CF_API_KEY`, `KEYS_MODRINTH_API_KEY`, `PREFERS_MINECRAFT_DIR`, and `PREFERS_THEME` for local configuration.
