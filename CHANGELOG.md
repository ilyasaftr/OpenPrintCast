# Changelog

All notable changes to OpenPrintCast are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Add user-visible changes under **Unreleased** as they land. When cutting a
release, rename that section to the version and date, for example
`## [0.4.0] - 2026-12-20`. The release workflow copies that section into the
GitHub release notes and fails if it is missing or empty, so a release never
ships without notes.

## [Unreleased]

### Added

- Sharing now runs in a Windows service that starts with the PC, so
  printers are available before anyone signs in. The app manages the
  service; changing shared printers or settings needs administrator
  rights, while viewing status and cancelling jobs does not. The
  installer installs and starts the service, and uninstalling removes
  it. Per-user printer connections are not shared in service mode; use
  local USB or TCP/IP queues. If the service is not installed or not
  running, the app shares printers itself like before (standalone
  fallback, per-user settings, no administrator rights needed) and
  offers to install or start the service; when the service appears,
  sharing hands over to it automatically.

### Changed

- Very large pages are no longer rejected as oversized as soon: the
  decoded-page limit rose from 50 million pixels to 67,108,864 pixels
  (256 MiB of RGBA), for raster, image and PDF jobs alike.

### Fixed

- The window no longer shifts around as state changes: the Scan
  Again button keeps its icon and label in place while scanning, the
  scanning caption, shared count, ink levels and compatibility
  warnings reserve their space instead of pushing printer rows, job
  rows keep one height when a job fails or finishes, the status pill,
  tabs and badges, banners, settings rows and the update row keep
  their geometry across states, and buttons no longer resize when
  they change label, role or busy state.
- Thermal label printers: a full-bleed 100x150mm or 4x6in page now
  prints at 1:1 instead of shrinking by the printable margins, a
  leftover driver scaling percentage is reset to 100%, 4x6in and
  100x150mm requests select each other's form, and a PDF job that
  names no media picks the printer form matching its first page.

- The installer now adds a Start Menu shortcut, so OpenPrintCast appears in
  Windows Search, plus an uninstall shortcut and an optional desktop icon.
- Installing over an existing OpenPrintCast no longer fails when the old
  service registration is still draining: repair updates the service in
  place instead of deleting and recreating it, service commands ask
  Windows only for the rights they need (so status works without
  administrator rights), and a failed service install now shows the
  actual error instead of asking you to run setup as administrator.
  Repairing over an existing service no longer fails locking down the
  machine-wide settings folder when its files are owned by the service
  account, or setting its recovery actions ("set recovery actions:
  Access is denied" left the service stopped after setup). Enabling
  the service from the app while it is sharing standalone now hands
  port 631 over in sync instead of the service failing with "port
  already in use" against the app: standalone sharing stops first,
  resumes if setup fails or is cancelled, and the handover retry no
  longer flashes a port-conflict warning.
- `serve --headless` debugging no longer writes printer discovery into
  the machine-wide service settings unless `--service` is given, the
  `printers` command now lists the Print to Folder destination, and an
  update aborts instead of replacing files when the service state
  cannot be determined. When the service state is unknown, the app
  offers Repair instead of Install.

### Security

- A config pre-created in the machine-wide settings folder by another
  local user before first install is no longer trusted: setup verifies
  who owns the existing files and who could rewrite them, moves
  untrusted files aside, and only then starts the service. Settings
  from a previous install are kept. The one-time import of your
  existing per-user settings now happens from the app running as you,
  so it still finds your settings when setup was approved with another
  administrator's credentials; silent installs import on the first app
  launch.
- Updated dependencies, including golang.org/x/net v0.64.0 and Go 1.27.5,
  fixing the vulnerabilities reported by govulncheck.

## [0.3.2] - 2026-12-05

### Added

- Signed in-app updates. Updater-enabled builds can download, verify,
  install, and restart from inside the app. Program Files installs ask for
  administrator approval.

## [0.3.1] - 2026-12-05

### Added

- Multilingual support with 20 locales: English, Simplified Chinese, Hindi,
  Spanish, Arabic, French, Bengali, Portuguese, Russian, Indonesian, Urdu,
  German, Japanese, Nigerian Pidgin, Egyptian Arabic, Marathi, Vietnamese,
  Telugu, Hausa, and Turkish. By default the app follows your system
  language; change it in **Settings > General**.

### Fixed

- Duplicate printer queues for the same port are now deduplicated, so a
  printer no longer appears more than once.

## [0.0.3] - 2026-12-04

### Added

- Epson driver quality capabilities are now offered to clients.
- Print job progress from the Windows print queue is tracked and shown.

### Fixed

- Epson USB printer status detection.
- The printer's default resolution is preserved for unknown modes.

## [0.0.2] - 2026-11-26

### Added

- Ink levels and device facts are read from USB printers, Epson first.
- Supply levels are shown in the app.
- The device's own page counters are published when the printer keeps them.

### Fixed

- Print jobs wedged in the Windows print pipeline no longer stay stuck.
- Settings switches no longer flip when switching sections, and the
  maximized settings window is centered.
- The firewall state is read without elevation through the COM API.

## [0.0.1] - 2026-11-23

### Added

- First release. Share a Windows PC's printers as AirPrint and IPP
  Everywhere printers for iPhone, iPad, Mac, and Android, with an installer
  and a standalone executable for amd64 and arm64.

[Unreleased]: https://github.com/ilyasaftr/OpenPrintCast/compare/v0.3.2...HEAD
[0.3.2]: https://github.com/ilyasaftr/OpenPrintCast/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/ilyasaftr/OpenPrintCast/compare/v0.0.3...v0.3.1
[0.0.3]: https://github.com/ilyasaftr/OpenPrintCast/compare/v0.0.2...v0.0.3
[0.0.2]: https://github.com/ilyasaftr/OpenPrintCast/compare/v0.0.1...v0.0.2
[0.0.1]: https://github.com/ilyasaftr/OpenPrintCast/releases/tag/v0.0.1
