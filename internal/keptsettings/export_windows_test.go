// SPDX-License-Identifier: BUSL-1.1

package keptsettings

// SetVendorKey puts the records below path until the returned func is called.
func SetVendorKey(path string) (restore func()) {
	before := vendorKey
	vendorKey = path
	return func() { vendorKey = before }
}
