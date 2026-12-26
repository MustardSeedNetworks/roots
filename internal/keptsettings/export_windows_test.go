// SPDX-License-Identifier: BUSL-1.1

package keptsettings

// DropNotedAfter is [DropNoted] with flushSettings in place of [FlushService], and
// FlushOpenService what that does with the key it has opened.
var (
	DropNotedAfter   = dropNoted
	FlushOpenService = flushService
)

// SetVendorKey puts the records below path until the returned func is called.
func SetVendorKey(path string) (restore func()) {
	before := vendorKey
	vendorKey = path
	return func() { vendorKey = before }
}
