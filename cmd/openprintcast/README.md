# OpenPrintCast — native UI app

The `openprintcast` command is the mygo native-UI desktop shell: main
window with Printers / Jobs / Settings pages plus a system-tray icon (menu:
Open, Pause/Resume, Printers with a sharing checkbox each, Check for
Updates, Open Log File, Quit). It drives the `core`, `net`, `winspool` and
`updatecheck` packages under `internal/`. It is a per-user tray app, not a
Windows service.

## Prerequisites

`go.mod` pins the mygo release and lists the CLI as a tool (`tool
github.com/egoist/mygo/cmd/mygo`), so `go tool mygo` works without a separate
install.

`mygo.json` in this directory is the project configuration (`main: "."`).

## Develop and build

```sh
# from this directory
go tool mygo dev    # live-reload development app
go tool mygo build  # packaged builds, one directory per platform
```

`mygo build` writes one directory per platform (see `out` in the
[configuration docs](https://github.com/egoist/mygo/blob/v0.10.0/docs/configuration.md)).
Releases use `go tool mygo build` to generate the Windows executable, signed
update archive, and platform manifest. The release workflow then packages the
MyGo-listed app files and `.mygo-files` with the existing Inno Setup installer
(`installer.iss`).

## Signed updates

`mygo.json` contains the public update key and GitHub repository. The matching
private key is kept outside the repository and supplied to release builds as
the GitHub Actions secret `MYGO_UPDATER_PRIVATE_KEY`; the workflow fails
rather than publish an unsigned updater release. Generate a replacement pair
with `go tool mygo keygen -o <private-directory>`. Never commit the private
key, and keep a secure backup: existing installs accept updates signed only
with that key.

The current all-users installer uses Program Files, so MyGo installs updates
through a UAC-approved helper. The unelevated app performs the restart after
the signed update is installed. Builds that predate the embedded updater need
one manual update before they can use in-app installation. Keep the app in
Program Files while the firewall fixer elevates this executable; moving it to
a user-writable directory requires a separate ACL-protected firewall helper.

## Notes

- Builds are cgo-free: `CGO_ENABLED=0 go build ./...` from the repository
  root.
- Linux needs a display; headless CI can only compile-check.
- Only one instance runs: a second launch exits and brings the first
  window forward (`RequestSingleInstanceLock`).
- Settings persist to `os.UserConfigDir()/OpenPrintCast/config.json`
  (`%APPDATA%` on Windows), saved atomically with a `config.json.bak`
  backup that is used to recover a damaged file. A legacy `config.json`
  beside the executable is imported once. Closing the window hides it to
  the tray; Quit comes from the tray menu.
- Settings > Startup "Start with Windows" calls `mygo.App.SetOpenAtLogin`, a
  per-user `Run` entry on Windows; the app then starts hidden in the tray.
  The first updater-enabled build migrates the legacy executable-name entry
  to MyGo's package identifier, preserving a Task Manager-disabled state.
  The installer's uninstall step removes either value name.
- Logs are structured (`log/slog`) in rolling files
  `%LOCALAPPDATA%\OpenPrintCast\openprintcast-YYYYMMDD.log` (`-2`,
  `-3` after 5 MiB; the 5 newest kept). Settings > Diagnostics "Verbose
  logging" lowers the level; the tray's Open Log File opens the current file.
