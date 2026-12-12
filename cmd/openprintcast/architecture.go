package main

import (
	"github.com/ilyasaftr/OpenPrintCast/internal/engine"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
)

// Transitional aliases while the tray is rewired onto the engine/IPC
// boundary. The definitions live in internal/engine and internal/ipc;
// these names keep the tray and CLI compiling during the move and are
// removed as call sites migrate.
type (
	ipcClient            = ipc.Client
	ipcStatus            = ipc.Status
	ipcPrinter           = ipc.Printer
	ipcEvent             = ipc.Event
	ipcError             = ipc.Error
	ipcClientInfo        = ipc.ClientInfo
	ipcServer            = ipc.Server
	configPatch          = ipc.ConfigPatch
	dataPaths            = engine.Paths
	historyRecorder      = engine.HistoryRecorder
	jobHistory           = engine.History
	historyStore         = engine.HistoryStore
	nopJobHistory        = engine.NopHistory
	localOnlyBackend     = engine.LocalOnlyBackend
	renderSettingsSetter = engine.RenderSettingsSetter
	supplyReadingSetter  = engine.SupplyReadingSetter
)

const (
	ipcProtocolVersion = ipc.ProtocolVersion
	configFileName     = engine.ConfigFileName
	configDirMode      = engine.ConfigDirMode
	folderPrinterID    = engine.FolderPrinterID
	printerIDPrefix    = engine.PrinterIDPrefix
)

var (
	dialIPC            = ipc.Dial
	probeIPC           = ipc.Probe
	subscribeIPCEvents = ipc.SubscribeEvents
	listenIPC          = ipc.Listen
	identifyIPCClient  = ipc.IdentifyClient
	errIPCUnavailable  = ipc.ErrUnavailable
	ipcPrinterFrom     = ipc.PrinterFrom
	patchFromConfig    = ipc.PatchFromConfig
	patchForKey        = ipc.PatchForKey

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
	overlaySaved                  = engine.OverlaySaved
	folderPrinterFor              = engine.FolderPrinterFor
	renderSettingsFrom            = engine.RenderSettingsFrom
	applyReadSupplyLevels         = engine.ApplyReadSupplyLevels
	newHistoryRecorder            = engine.NewHistoryRecorder
	attachJobHistory              = engine.AttachJobHistory
	jobHistoryPath                = engine.JobHistoryPath
	runServerForever              = engine.RunServerForever
	userDataPaths                 = engine.UserDataPaths
	serviceDataPaths              = engine.ServiceDataPaths
	serviceDataDir                = engine.ServiceDataDir
	clearedFromEntries            = engine.ClearedFromEntries
	dataPathsFor                  = engine.PathsFor
)
