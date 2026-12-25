// SPDX-License-Identifier: BUSL-1.1

package instance

const AcquirePatience = acquirePatience

func AcquireOnce(dir string) (*Lock, error) { return acquire(dir, 0) }
