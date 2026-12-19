//go:build !windows

package main

// attachConsole is a no-op off Windows: the binary is a normal console
// program there and inherits working standard streams.
func attachConsole() {}
