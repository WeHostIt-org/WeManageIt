package agent

import (
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"wemanageit/internal/agentprotocol"
)

var wtsQuery = windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")

// wtsInfo is WTSINFOW. Its times count 100 nanoseconds since 1601.
type wtsInfo struct {
	State, SessionID                                         uint32
	_                                                        [6]uint32
	Station                                                  [32]uint16
	Domain                                                   [17]uint16
	User                                                     [21]uint16
	Connected, Disconnected, LastInput, SignedIn, CurrentNow int64
}

// windowsSessions lists who is signed in, at the computer or over Remote
// Desktop.
func windowsSessions() ([]agentprotocol.DeviceSession, error) {
	var first *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &first, &count); err != nil {
		return nil, err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(first)))
	out := []agentprotocol.DeviceSession{}
	for _, s := range unsafe.Slice(first, count) {
		const sessionInfo = 24 // WTSSessionInfo
		var raw *wtsInfo
		var size uint32
		ok, _, _ := wtsQuery.Call(0, uintptr(s.SessionID), sessionInfo, uintptr(unsafe.Pointer(&raw)), uintptr(unsafe.Pointer(&size)))
		if ok == 0 || raw == nil {
			continue
		}
		info := wtsInfo{}
		if uintptr(size) >= unsafe.Sizeof(info) {
			info = *raw
		}
		windows.WTSFreeMemory(uintptr(unsafe.Pointer(raw)))
		user := windows.UTF16ToString(info.User[:])
		if user == "" {
			continue
		}
		if domain := windows.UTF16ToString(info.Domain[:]); domain != "" {
			user = domain + `\` + user
		}
		one := agentprotocol.DeviceSession{User: capText(user), Kind: "graphical", Active: s.State == windows.WTSActive}
		if strings.HasPrefix(strings.ToUpper(windows.UTF16ToString(info.Station[:])), "RDP") {
			one.Kind = "remote"
		}
		if info.SignedIn > 0 {
			ft := windows.Filetime{LowDateTime: uint32(info.SignedIn), HighDateTime: uint32(info.SignedIn >> 32)}
			at := time.Unix(0, ft.Nanoseconds()).UTC()
			one.Since = &at
		}
		out = append(out, one)
	}
	return out, nil
}
