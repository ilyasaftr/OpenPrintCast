// Package engine is the OpenPrintCast service core: it owns sharing
// (IPP/mDNS), the machine configuration, printer discovery, the job
// queue and history, and render supervision. It has no UI dependency;
// the tray and CLI manage it over internal/ipc. The Windows service
// host and `serve --headless` are its two entry modes.
package engine
