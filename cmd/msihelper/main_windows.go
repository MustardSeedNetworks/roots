// SPDX-License-Identifier: BUSL-1.1

// Command msihelper is the program inside a product's Windows installer package.
// The windows-msi action builds it from the product's own version of this module.
package main

import (
	"os"

	"github.com/MustardSeedNetworks/roots/internal/msihelper"
)

// product is set with -ldflags -X, see [msihelper.Decode].
var product string

func main() { os.Exit(msihelper.Main(product, os.Args[1:], os.Stdout)) }
