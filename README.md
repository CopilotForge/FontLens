# FontLens

English · [简体中文](README.zh-CN.md)

FontLens (字镜) is an offline font browser for **Windows 11 x64**. It uses Go and MyGo for the native interface, DirectWrite for text layout, and Direct2D to draw font previews. Windows 10 x64 compatibility is untested.

![FontLens in light mode with Bell MT Italic and Bodoni MT Bold Italic selected for comparison. The details pane shows a Bodoni sample and coverage of Latin Unicode blocks.](docs/screenshots/fontlens-en.png)

## Download

Download `FontLens-vX.Y.Z-win-x64.exe` from [GitHub Releases](https://github.com/CopilotForge/FontLens/releases) and double-click it to run. FontLens is portable and requires no installation. The language switch is available starting with v0.6.0.

## Features

- **Browse and search fonts.** Browse fonts installed for the system or current user, or scan local folders and their subfolders. FontLens supports TTF, OTF, TTC, OTC, WOFF, and WOFF2. Search by full name, family name in any language recorded in the font, or filename. Filter by format and sort names in natural order. Within the current scope, the list shows the first face found for each full name.
- **Preview and compare.** The list draws each family name in its own font. Use the same sample in the details pane and when comparing 2–4 faces side by side. Previews use the exact file and face, with missing glyphs left blank. Choose from 12 editable literary samples or enter custom text, and adjust font size, line spacing, variable font axes, or named instances.
- **Inspect font data.** See the preview and coverage in **Overview**. Search **Properties**, **Names**, or **Tables** and browse the raw bytes of each table one page at a time.
- **Check character coverage.** View covered counts, percentages, and missing counts for GB2312, GBK, GB18030-2022, the Table of General Standard Chinese Characters, Big5, HKSCS, Japanese and Korean character sets, and Unicode 17.0 blocks. Filter for missing characters, import UTF-8 character lists, and drag character set cards to reorder them.
- **Customize the interface.** Switch between Simplified Chinese and English and choose a light, dark, or system theme. FontLens remembers the language, source folders, pane widths, and preview text.

## Quick start

1. Choose **All fonts** or **System fonts** in the sidebar, or select **Add folder** to browse a local font collection. Select a folder in the tree to narrow the list.
2. Select a row to view font details and coverage, or double-click it to open the font file. Right-click the row to copy the family name, copy the font file for pasting into another folder, or select it in File Explorer.
3. Check 2–4 rows and click **Compare** to preview them side by side with the same text.

On first launch, FontLens uses Simplified Chinese if Chinese is the first preferred language in Windows, and English otherwise. Click **English** or **中文** at the bottom of the sidebar to switch. For more details, see the [user guide](docs/USER.md).

Browsing, previews, and coverage work offline. Removing a source leaves its font files intact. FontLens stores preferences in `settings.json`, imported character sets in `charsets.json`, and the SQLite cache in `index.db` under `%LocalAppData%\FontLens\`. Use **Manage cache** in the sidebar to check disk usage or clear the index and coverage results.

The interface uses CPU rendering by default. To enable GPU acceleration for the interface, set `MYGO_GPU=1` before launching the app.

## Build and verify

Install **PowerShell 7** and **Go 1.27.3**, then run these commands from the repository root.

```powershell
$env:CGO_ENABLED = "0"
$env:GOFLAGS = "-mod=readonly"
go tool mygo build -platform windows/amd64 -skip-installer
```

The first build downloads the Go dependencies, including the pinned MyGo v0.10.0. The executable is written to `dist/windows-amd64/FontLens.exe`. It embeds the icon and application data and can be distributed on its own.

Run the static checks and the built-in self-check before submitting changes.

```powershell
go vet ./...
go tool mygo vet
./dist/windows-amd64/FontLens.exe --self-check | Out-Host
./dist/windows-amd64/FontLens.exe --version | Out-Host
```

The self-check covers character set totals and import validation, sorting and deduplication, system font enumeration, font parsing, preview rendering, and caching. To check a specific font with your own sample, run `./dist/windows-amd64/FontLens.exe --self-check "C:\Fonts\example.ttf" "FontLens 123" | Out-Host`. A failure returns a nonzero exit code.

## Contributing and releases

Open pull requests against `main` and follow the Angular Commit Message Guidelines for PR titles. The Windows workflow defines formatting and static checks, a portable EXE build, version validation, a self-check, and a startup check. It retains build artifacts for seven days.

To prepare a release, update the version in [`mygo.json`](mygo.json) and add `releases/vX.Y.Z.md` in the same PR. A version change merged into `main` triggers the release workflow, which builds and verifies the commit, then publishes `FontLens-vX.Y.Z-win-x64.exe` to GitHub Releases.

## Source layout

| Path | Purpose |
| --- | --- |
| `main.go`, `internal/app/` | Entry point, app lifecycle, native interface, settings, and self-check |
| `internal/fonts/` | Font enumeration, parsing, metadata, and raw table access |
| `internal/preview/` | DirectWrite previews and literary samples |
| `internal/coverage/`, `internal/codepoints/` | Built-in and imported character sets, coverage, and code point sets |
| `internal/store/` | SQLite font index and coverage cache |

## Data and licensing

The source code is available under the [MIT license](LICENSE). Built-in character sets live in `internal/coverage/data/`. GB18030 implementation level 3 includes the 2024 amendment. Unicode 17.0 block totals exclude unassigned, surrogate, and private-use code points. Private-use areas are listed separately. For versions, counting rules, and sources, see [Built-in character sets](docs/CHARSETS.md).

For literary sample credits and licenses for dependencies and data, see [Preview text sources](docs/PREVIEW_TEXTS.md) and [Third-party licenses (Chinese)](third_party/licenses/README.md).
