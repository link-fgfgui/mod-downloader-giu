# mod-downloader

A desktop Minecraft mod downloader and local mod manager built with Go and giu.

`mod-downloader` helps you search Modrinth and CurseForge, filter releases by Minecraft version and mod loader, install matching jars into a selected Minecraft instance, and inspect the mods already present in that instance. It focuses on downloading and managing mod files; it is not a launcher.

## Features

- Search Minecraft mods across Modrinth and CurseForge.
- Filter results by Minecraft version and loader.
- Install matching mod files into the selected instance's `mods` directory.
- Queue downloads and show per-result install/update/conflict states.
- Resolve required platform dependencies where provider metadata exposes them.
- Pin a specific project version for future installs.
- Scan local `mods` folders and display installed mod IDs, versions, files, and enabled state.
- Parse mod metadata directly from jars, including Fabric, Forge, NeoForge, jar-in-jar metadata, nested jars, and manifest-backed `${file.jarVersion}` values.
- Cache platform and jar metadata locally with BuntDB.

## Supported Sources And Loaders

Sources:

- Modrinth
- CurseForge, when a CurseForge API key is configured

Loaders:

- Fabric
- Forge
- NeoForge

## Configuration

Configuration is read from `mod-downloader.toml` in the working directory and can also be provided through environment variables.

```toml
[keys]
curseforge_api_key = "your-curseforge-api-key"
modrinth_api_key = ""

[preferences]
theme = "dark"
minecraft_dir = "/path/to/.minecraft"
```

Environment variables:

- `KEYS_CF_API_KEY`
- `KEYS_MODRINTH_API_KEY`
- `PREFERS_MINECRAFT_DIR`
- `PREFERS_THEME`

The app also lets you choose the `.minecraft` directory from the UI.

## Development

Requirements:

- Go 1.25+
- A C/C++ toolchain and the system OpenGL/GLFW dependencies required by giu.

Run from the repository root:

```bash
go run .
```

Build a binary:

```bash
go build .
```

Run tests:

```bash
go test ./...
```

The legacy `frontend/` directory remains in the repository as migration reference material; the app entrypoint is now the giu UI in Go.

## Data Files

The app stores local runtime data in the working directory:

- `mod-downloader.toml` for configuration
- `mods.buntdb` for cached mod platform and jar metadata
