package main

import (
	"github.com/ilyasaftr/OpenPrintCast/internal/engine"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
)

// Short names for the engine/IPC boundary types the tray and CLI use
// throughout. The definitions live in internal/engine and internal/ipc.
type (
	ipcClient         = ipc.Client
	ipcStatus         = ipc.Status
	ipcPrinter        = ipc.Printer
	ipcPrinterDetails = ipc.PrinterDetails
	ipcEvent          = ipc.Event
	ipcError          = ipc.Error
	ipcClientInfo     = ipc.ClientInfo
	configPatch       = ipc.ConfigPatch
	dataPaths         = engine.Paths
	historyRecorder   = engine.HistoryRecorder
	jobHistory        = engine.History
	legacyImport      = ipc.LegacyImport
	localOnlyBackend  = engine.LocalOnlyBackend
)

const (
	configFileName  = engine.ConfigFileName
	configDirMode   = engine.ConfigDirMode
	folderPrinterID = engine.FolderPrinterID
	printerIDPrefix = engine.PrinterIDPrefix
)

var (
	dialIPC            = ipc.Dial
	probeIPC           = ipc.Probe
	subscribeIPCEvents = ipc.SubscribeEvents
	listenIPC          = ipc.Listen
	errIPCUnavailable  = ipc.ErrUnavailable
	ipcPrinterFrom     = ipc.PrinterFrom
	patchFromConfig    = ipc.PatchFromConfig

	loadConfig                    = engine.LoadConfigFile
	configPath                    = engine.UserConfigPath
	discoverPrinters              = engine.DiscoverPrinters
	deduplicatePrinterDescriptors = engine.DeduplicatePrinterDescriptors
	seedPrinters                  = engine.SeedPrinters
	seedPrintersWithSaved         = engine.SeedPrintersWithSaved
	applySavedPrinters            = engine.ApplySavedPrinters
	orderPrinters                 = engine.OrderPrinters
	windowsNameKey                = engine.WindowsNameKey
	slugify                       = engine.Slugify
	folderPrinterFor              = engine.FolderPrinterFor
	applyReadSupplyLevels         = engine.ApplyReadSupplyLevels
	newHistoryRecorder            = engine.NewHistoryRecorder
	attachJobHistory              = engine.AttachJobHistory
	jobHistoryPath                = engine.JobHistoryPath
	userDataPaths                 = engine.UserDataPaths
	serviceDataPaths              = engine.ServiceDataPaths
	serviceDataDir                = engine.ServiceDataDir
	dataPathsFor                  = engine.PathsFor
	importPendingPath             = engine.ImportPendingPath
	newLocalOnlyBackend           = engine.NewLocalOnlyBackend
)
