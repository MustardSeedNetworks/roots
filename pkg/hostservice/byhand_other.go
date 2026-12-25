// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package hostservice

func (s Service) checkByHand(ByHand) error { return nil }
