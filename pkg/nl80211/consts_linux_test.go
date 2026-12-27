// SPDX-License-Identifier: BUSL-1.1

//go:build linux

package nl80211

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestConstantsMatchKernel checks the values spelled out in nl80211.go
// against golang.org/x/sys/unix, which generates them from the kernel
// headers but only for Linux.
func TestConstantsMatchKernel(t *testing.T) {
	ints := []struct {
		name      string
		got, want int
	}{
		{"CMD_GET_INTERFACE", cmdGetInterface, unix.NL80211_CMD_GET_INTERFACE},
		{"CMD_NEW_INTERFACE", cmdNewInterface, unix.NL80211_CMD_NEW_INTERFACE},
		{"CMD_DEL_INTERFACE", cmdDelInterface, unix.NL80211_CMD_DEL_INTERFACE},
		{"CMD_GET_SCAN", cmdGetScan, unix.NL80211_CMD_GET_SCAN},
		{"CMD_TRIGGER_SCAN", cmdTriggerScan, unix.NL80211_CMD_TRIGGER_SCAN},
		{"CMD_NEW_SCAN_RESULTS", cmdNewScanResults, unix.NL80211_CMD_NEW_SCAN_RESULTS},
		{"CMD_SCAN_ABORTED", cmdScanAborted, unix.NL80211_CMD_SCAN_ABORTED},
		{"CMD_START_P2P_DEVICE", cmdStartP2PDevice, unix.NL80211_CMD_START_P2P_DEVICE},
		{"CMD_STOP_P2P_DEVICE", cmdStopP2PDevice, unix.NL80211_CMD_STOP_P2P_DEVICE},
		{"ATTR_WIPHY", attrWiphy, unix.NL80211_ATTR_WIPHY},
		{"ATTR_IFINDEX", attrIfindex, unix.NL80211_ATTR_IFINDEX},
		{"ATTR_IFNAME", attrIfname, unix.NL80211_ATTR_IFNAME},
		{"ATTR_IFTYPE", attrIftype, unix.NL80211_ATTR_IFTYPE},
		{"ATTR_SCAN_FREQUENCIES", attrScanFreqs, unix.NL80211_ATTR_SCAN_FREQUENCIES},
		{"ATTR_SCAN_SSIDS", attrScanSSIDs, unix.NL80211_ATTR_SCAN_SSIDS},
		{"ATTR_BSS", attrBSS, unix.NL80211_ATTR_BSS},
		{"ATTR_WDEV", attrWdev, unix.NL80211_ATTR_WDEV},
		{"CMD_GET_WIPHY", cmdGetWiphy, unix.NL80211_CMD_GET_WIPHY},
		{"CMD_SET_CHANNEL", cmdSetChannel, unix.NL80211_CMD_SET_CHANNEL},
		{"ATTR_WIPHY_BANDS", attrWiphyBands, unix.NL80211_ATTR_WIPHY_BANDS},
		{"ATTR_WIPHY_FREQ", attrWiphyFreq, unix.NL80211_ATTR_WIPHY_FREQ},
		{"ATTR_SPLIT_WIPHY_DUMP", attrSplitWiphyDump, unix.NL80211_ATTR_SPLIT_WIPHY_DUMP},
		{"BAND_ATTR_FREQS", bandFreqs, unix.NL80211_BAND_ATTR_FREQS},
		{"FREQUENCY_ATTR_FREQ", freqMHz, unix.NL80211_FREQUENCY_ATTR_FREQ},
		{"FREQUENCY_ATTR_DISABLED", freqDisabled, unix.NL80211_FREQUENCY_ATTR_DISABLED},
		{"BSS_BSSID", bssBSSID, unix.NL80211_BSS_BSSID},
		{"BSS_FREQUENCY", bssFrequency, unix.NL80211_BSS_FREQUENCY},
		{"BSS_CAPABILITY", bssCapability, unix.NL80211_BSS_CAPABILITY},
		{"BSS_INFORMATION_ELEMENTS", bssInformationElements, unix.NL80211_BSS_INFORMATION_ELEMENTS},
		{"BSS_SIGNAL_MBM", bssSignalMBM, unix.NL80211_BSS_SIGNAL_MBM},
		{"BSS_SIGNAL_UNSPEC", bssSignalUnspec, unix.NL80211_BSS_SIGNAL_UNSPEC},
		{"BSS_STATUS", bssStatus, unix.NL80211_BSS_STATUS},
		{"BSS_SEEN_MS_AGO", bssSeenMsAgo, unix.NL80211_BSS_SEEN_MS_AGO},
		{"BSS_BEACON_IES", bssBeaconIEs, unix.NL80211_BSS_BEACON_IES},
		{"BSS_STATUS_ASSOCIATED", bssStatusAssociated, unix.NL80211_BSS_STATUS_ASSOCIATED},
		{"IFTYPE_UNSPECIFIED", int(IfTypeUnspecified), unix.NL80211_IFTYPE_UNSPECIFIED},
		{"IFTYPE_STATION", int(IfTypeStation), unix.NL80211_IFTYPE_STATION},
		{"IFTYPE_MONITOR", int(IfTypeMonitor), unix.NL80211_IFTYPE_MONITOR},
		{"IFTYPE_P2P_DEVICE", int(IfTypeP2PDevice), unix.NL80211_IFTYPE_P2P_DEVICE},
	}
	for _, c := range ints {
		if c.got != c.want {
			t.Errorf("NL80211_%s = %d here, %d in the kernel headers", c.name, c.got, c.want)
		}
	}
	if familyName != unix.NL80211_GENL_NAME || groupScan != unix.NL80211_MULTICAST_GROUP_SCAN {
		t.Errorf("family %q, scan group %q; kernel headers say %q, %q",
			familyName, groupScan, unix.NL80211_GENL_NAME, unix.NL80211_MULTICAST_GROUP_SCAN)
	}
}
