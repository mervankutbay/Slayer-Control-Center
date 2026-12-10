//go:build windows

package main

// Ağ hızı için toplam bayt sayaçları, doğrudan iphlpapi'den (eskiden yardımcı her saniye
// Get-NetAdapterStatistics çağırıyordu: WMI/CIM sağlayıcısı boşta işlemciyi en çok meşgul edenlerdendi).

import (
	"syscall"
	"unsafe"
)

var (
	iphlpapi      = syscall.NewLazyDLL("iphlpapi.dll")
	pGetIfTable2  = iphlpapi.NewProc("GetIfTable2")
	pFreeMibTable = iphlpapi.NewProc("FreeMibTable")
)

// MIB_IF_ROW2 (x64): boyut 1352; bayrak 1152, InOctets 1208, OutOctets 1280, Type 1128
const (
	ifSatirBoy = 1352
	ifBayrakOf = 1152
	ifTurOf    = 1128
	ifGelenOf  = 1208
	ifGidenOf  = 1280
)

func agBaytlari() (al, ver float64, ok bool) {
	var t uintptr
	if r, _, _ := pGetIfTable2.Call(uintptr(unsafe.Pointer(&t))); r != 0 || t == 0 {
		return 0, 0, false
	}
	defer pFreeMibTable.Call(t)
	n := *(*uint32)(unsafe.Pointer(t))
	for i := uintptr(0); i < uintptr(n); i++ {
		s := t + 8 + i*ifSatirBoy
		bayrak := *(*byte)(unsafe.Pointer(s + ifBayrakOf))
		tur := *(*uint32)(unsafe.Pointer(s + ifTurOf))
		if bayrak&1 == 0 || bayrak&2 != 0 || tur == 24 { // donanım arayüzü, filtre değil, loopback değil
			continue
		}
		al += float64(*(*uint64)(unsafe.Pointer(s + ifGelenOf)))
		ver += float64(*(*uint64)(unsafe.Pointer(s + ifGidenOf)))
	}
	return al, ver, true
}
