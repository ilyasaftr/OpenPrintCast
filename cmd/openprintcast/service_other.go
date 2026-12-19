//go:build !windows

package main

import (
	"errors"
	"os"
)

// errServiceUnsupported is returned by the service controller off Windows.
var errServiceUnsupported = errors.New("windows service mode is only available on Windows")

// unsupportedServiceController keeps the CLI dispatch identical off
// Windows; every operation reports the platform limit instead of
// pretending to work.
type unsupportedServiceController struct{}

func newServiceController() serviceController { return unsupportedServiceController{} }

func (unsupportedServiceController) Install(serviceSpec) error { return errServiceUnsupported }
func (unsupportedServiceController) Repair(serviceSpec) error  { return errServiceUnsupported }
func (unsupportedServiceController) Uninstall() error          { return errServiceUnsupported }
func (unsupportedServiceController) PrepareDataDir() (dataDirPrep, error) {
	return dataDirPrep{}, errServiceUnsupported
}
func (unsupportedServiceController) Start() error { return errServiceUnsupported }
func (unsupportedServiceController) Stop() error  { return errServiceUnsupported }
func (unsupportedServiceController) Run() error   { return errServiceUnsupported }

func (unsupportedServiceController) Status() (serviceState, error) {
	return serviceState{Installed: false, State: "unsupported"}, nil
}

// spoolerState has no spooler to ask off Windows.
func spoolerState() (string, error) { return "", errServiceUnsupported }

// serviceExePath mirrors the Windows helper for shared CLI code.
func serviceExePath() (string, error) { return os.Executable() }
