// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package winservice

import "context"

// Install is unavailable off Windows.
func (Service) Install() (bool, error) { return false, ErrUnsupported }

// Start is unavailable off Windows.
func (Service) Start() error { return ErrUnsupported }

// Stop is unavailable off Windows.
func (Service) Stop() error { return ErrUnsupported }

// Status is unavailable off Windows.
func (Service) Status() (State, error) { return 0, ErrUnsupported }

// StopReason is unavailable off Windows.
func (Service) StopReason() (string, error) { return "", ErrUnsupported }

// Uninstall is unavailable off Windows.
func (Service) Uninstall() error { return ErrUnsupported }

// Run is unavailable off Windows.
func (Service) Run(func() (func(context.Context) error, error)) error { return ErrUnsupported }

func installedEnvironment(string) ([]string, error) { return nil, nil }
