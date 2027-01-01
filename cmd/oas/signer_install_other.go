//go:build !linux && !darwin

package main

import (
	"errors"
	"io"
)

var errNoSigner = errors.New("the signing program runs on Linux and macOS: this system doesn't say which user a local " +
	"program is asked by, so the key stays in the membership folder")

func installSigner(io.Writer) error   { return errNoSigner }
func uninstallSigner(io.Writer) error { return errNoSigner }
