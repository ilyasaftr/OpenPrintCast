//go:build !windows

package winspool

// platformSupplyTarget has no Windows port settings to read off Windows,
// so no printer has an SNMP source and Linux CI never touches the network.
func platformSupplyTarget(printer string) (snmpTarget, error) {
	return snmpTarget{}, errNoSupplySource
}

// printerPortName is unavailable without the Windows print spooler.
func printerPortName(string) (string, bool) {
	return "", false
}
