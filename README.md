<p align="center">
  <img src="assets/icon-256.png" alt="OpenPrintCast logo" width="128" height="128">
</p>

<h1 align="center">OpenPrintCast</h1>

<p align="center">
  Print from iPhone, iPad, Mac and Android to any printer on your Windows PC.
</p>

<p align="center">
  <img alt="License: GPL-3.0" src="https://img.shields.io/badge/license-GPL--3.0-blue">
  <img alt="Platform: Windows 10/11, amd64 and arm64" src="https://img.shields.io/badge/Windows-10%20%7C%2011%20%C2%B7%20amd64%20%7C%20arm64-0078d4">
  <img alt="Written in Go" src="https://img.shields.io/badge/Go-1.27-00add8">
  <a href="https://awesomemygo.dev/apps/openprintcast"><img alt="Listed on Awesome MyGo" src="https://awesomemygo.dev/badge.svg"></a>
</p>

OpenPrintCast shares the printers on a Windows PC as AirPrint and IPP
Everywhere printers. A Windows service does the sharing, so printing works
before anyone signs in and keeps working when the app is closed; the tray app
is where you manage it. iPhone, iPad, Mac and Android find the printers
automatically; there is nothing to install on the device.

## Features

- **Your existing printers.** Paper size, color, duplex, page ranges and copies,
  when the driver supports them.
- **Automatic discovery** over Bonjour on iOS, iPadOS, macOS and Android.
- **Print to Folder.** Save what you print as a PDF in a folder you choose.
- **Clear status.** Printer status, ink and toner levels, job history, cancel
  and failure details.
- **Multilingual support (20 locales).** English, Simplified Chinese, Hindi,
  Spanish, Arabic, French, Bengali, Portuguese, Russian, Indonesian, Urdu,
  German, Japanese, Nigerian Pidgin, Egyptian Arabic, Marathi, Vietnamese,
  Telugu, Hausa and Turkish. By default, the app follows your system language;
  change it in **Settings > General**.
- **Reachability check.** Spots a blocked port or a Public network and fixes the
  firewall in one click.
- **Works before sign-in.** Sharing runs as a Windows service under its own
  low-privilege account; the tray app only manages it.
- **Native and lightweight.** A single Windows executable written in Go, with a
  small memory footprint.

## Install

Download from [Releases](../../releases) and pick `amd64` (Intel, AMD) or
`arm64` (ARM, for example Snapdragon). What changed in each version is in
[CHANGELOG.md](CHANGELOG.md).

| File | Description |
| --- | --- |
| `OpenPrintCast-Setup-<version>-<arch>.exe` | Installer for all users. Installs and starts the service; optional firewall rule. |
| `OpenPrintCast-<arch>.exe` | The same program without the installer. Keep it in a fixed folder and choose **Install Service** in the app. |

## Use

1. Install OpenPrintCast. Setup installs and starts the service; the app runs
   in the tray and closing its window only hides it.
2. On the **Printers** tab, switch on the printers to share. Changing sharing
   settings asks for administrator approval, because they apply to every user
   of the PC.
3. On your device, pick the printer in the print dialog (on a Mac, add it in
   **Printers & Scanners**).

Only printers installed for the whole PC are shared (USB or TCP/IP queues).
A printer connection that belongs to your user account (`\\server\printer`)
does not exist for the service, so add it as a local TCP/IP printer instead.
If the service is ever stopped or removed, the app shows **Start Service** or
**Install Service** and reconnects on its own.

**Print to Folder:** choose a folder and switch it on. It appears on devices as
`Print to Folder (<computer name>)`, and each document is saved as a PDF named
after the job. Only page ranges apply.

## Supported documents

PDF, JPEG, PNG, Apple URF and PWG Raster, optionally `gzip` or `deflate`
compressed. Devices convert other formats before sending. IPP Everywhere is
declared for printers that report supply levels, checked by the CUPS `ipptool`
suites in CI (not PWG-certified).

## Troubleshooting

- **A device sees the printer but can't print.** Windows treats the network as
  Public, or the firewall blocks TCP 631. Use the banner on the Printers tab:
  **Open Network Settings** to switch to Private, or **Allow in Windows
  Firewall** (one UAC prompt, local subnet only). **Copy Diagnostics** gives you
  text to share when reporting a problem.
- **"iPhone, iPad and Mac can't print here".** The driver doesn't report paper
  sizes, orientation or resolution. Update it, then choose **Scan Again**.
- **Files.** Service settings, logs and job history:
  `%ProgramData%\OpenPrintCast` (tray menu > **Open Log File** opens the
  service log). Language, last tab and update choices stay per user in
  `%APPDATA%\OpenPrintCast\config.json`.
- **Upgrading from the tray-only versions.** Your printer choices, settings
  and job history are imported once when the service is installed. After
  that, the service copy is the one that counts.

## Privacy and security

Jobs are accepted over unencrypted IPP without authentication, so use a trusted
network. Supply levels are read from the printer's own address over read-only
SNMP. Update checks and signed update downloads use HTTPS with this
repository's GitHub Releases. When you choose **Download**, MyGo verifies the
update signature before installing and restarting the app; an installation in
Program Files asks Windows for administrator approval. The service is stopped
before files are replaced and restarted on the new version after. Updates are never
installed without that user action. SNMP and automatic update checks can both
be turned off in Settings. Builds predating the MyGo updater need one manual
update to an updater-enabled installer; subsequent installer updates can be
installed from the app. The non-installer executable continues to use the
release-page download flow.

## Command line

The same executable is the CLI. Read commands work without administrator
rights; changing sharing settings needs an elevated terminal.

```text
OpenPrintCast.exe status [--json]     Version, mode, printers, service state
OpenPrintCast.exe printers [--json]   Discovered printers and sharing state
OpenPrintCast.exe jobs [--json]       Finished job history
OpenPrintCast.exe doctor [--json]     Check config, printers, port, spooler, service
OpenPrintCast.exe logs [--tail N]     Print the newest service log
OpenPrintCast.exe pause | resume      Pause or resume sharing (admin)
OpenPrintCast.exe share <name>        Share a printer (admin)
OpenPrintCast.exe unshare <name>      Stop sharing a printer (admin)
OpenPrintCast.exe jobs cancel <id>    Cancel a running job
OpenPrintCast.exe config get [key]    Show engine settings
OpenPrintCast.exe config set <key> <value>
                                      Change a setting (admin), for example
                                      config set reverse_page_order true
OpenPrintCast.exe service install     Install + start the service (admin)
OpenPrintCast.exe service uninstall|start|stop|repair|status
OpenPrintCast.exe serve --headless    Run the engine in the foreground (debug)
OpenPrintCast.exe help                Full help, including the PowerShell note
```

## Build from source

```sh
go run ./cmd/openprintcast   # run
go test ./...                # test
```

CI checks amd64 and arm64. Pushing a `v*` tag builds the program, a signed MyGo
update archive and manifest, and an installer (`installer.iss`, Inno Setup) for
each.

## Built with

- [MyGo](https://github.com/egoist/mygo) — the native UI, system tray and
  startup.
- [goipp](https://github.com/OpenPrinting/goipp) — the IPP wire protocol.
- [miekg/dns](https://github.com/miekg/dns) — DNS-SD and mDNS messages.
- [gosnmp](https://github.com/gosnmp/gosnmp) — read-only SNMP for supply
  levels.
- [go-pdfium](https://github.com/klippa-app/go-pdfium) and
  [wazero](https://github.com/tetratelabs/wazero) — PDFium running as
  WebAssembly for PDF work.

## License

[GPL-3.0](LICENSE)
