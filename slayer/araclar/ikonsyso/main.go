// ikonsyso: bir .ico dosyasından Windows exe simgesi için .syso (COFF kaynak nesnesi) üretir.
// Go bunu derlerken exe'ye kendiliğinden ekler. Dış araç gerekmez.
//
//	go run ./araclar/ikonsyso slayer-simge.ico rsrc_windows_amd64.syso
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

type resim struct {
	gen, yuk, renk, ayrilmis byte
	duzlem, bit              uint16
	veri                     []byte
}

func main() {
	if len(os.Args) != 3 {
		fmt.Println("kullanım: ikonsyso <girdi.ico> <cikti.syso>")
		os.Exit(2)
	}
	ico, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	le := binary.LittleEndian
	if le.Uint16(ico[2:]) != 1 {
		panic("ico değil")
	}
	n := int(le.Uint16(ico[4:]))
	var rs []resim
	for i := 0; i < n; i++ {
		e := ico[6+16*i:]
		boy, ofs := le.Uint32(e[8:]), le.Uint32(e[12:])
		rs = append(rs, resim{e[0], e[1], e[2], e[3], le.Uint16(e[4:]), le.Uint16(e[6:]), ico[ofs : ofs+boy]})
	}
	// Grup simgesi (RT_GROUP_ICON) verisi
	var grup bytes.Buffer
	binary.Write(&grup, le, [3]uint16{0, 1, uint16(n)})
	for i, r := range rs {
		grup.Write([]byte{r.gen, r.yuk, r.renk, r.ayrilmis})
		binary.Write(&grup, le, r.duzlem)
		binary.Write(&grup, le, r.bit)
		binary.Write(&grup, le, uint32(len(r.veri)))
		binary.Write(&grup, le, uint16(i+1))
	}

	// Kaynak ağacı: tür → kimlik → dil (1033)
	type yaprak struct {
		tur, id uint32
		veri    []byte
	}
	var yapraklar []yaprak
	for i, r := range rs {
		yapraklar = append(yapraklar, yaprak{3, uint32(i + 1), r.veri})
	}
	yapraklar = append(yapraklar, yaprak{14, 1, grup.Bytes()})

	dizin := func(b *bytes.Buffer, girdiSay int) {
		binary.Write(b, le, uint32(0)) // özellikler
		binary.Write(b, le, uint32(0)) // zaman
		binary.Write(b, le, uint32(0)) // sürüm
		binary.Write(b, le, uint16(0)) // adlı girdi
		binary.Write(b, le, uint16(girdiSay))
	}
	// Yerleşim: kök(2 tür) | tür3 dizini(n) | tür14 dizini(1) | her yaprak için dil dizini(1) | veri girdileri | veriler
	kokBoy := 16 + 8*2
	tur3Boy := 16 + 8*n
	tur14Boy := 16 + 8
	dilBoy := 16 + 8
	toplamYaprak := len(yapraklar)
	tur3Ofs := kokBoy
	tur14Ofs := tur3Ofs + tur3Boy
	dilOfs := tur14Ofs + tur14Boy
	girdiOfs := dilOfs + dilBoy*toplamYaprak
	veriOfs := girdiOfs + 16*toplamYaprak

	var b bytes.Buffer
	dizin(&b, 2)
	binary.Write(&b, le, [2]uint32{3, 0x80000000 | uint32(tur3Ofs)})
	binary.Write(&b, le, [2]uint32{14, 0x80000000 | uint32(tur14Ofs)})
	dizin(&b, n)
	for i := 0; i < n; i++ {
		binary.Write(&b, le, [2]uint32{uint32(i + 1), 0x80000000 | uint32(dilOfs+dilBoy*i)})
	}
	dizin(&b, 1)
	binary.Write(&b, le, [2]uint32{1, 0x80000000 | uint32(dilOfs+dilBoy*n)})
	for i := range yapraklar {
		dizin(&b, 1)
		binary.Write(&b, le, [2]uint32{1033, uint32(girdiOfs + 16*i)})
	}
	var konumlar []uint32
	o := veriOfs
	for _, y := range yapraklar {
		konumlar = append(konumlar, uint32(b.Len()))
		binary.Write(&b, le, [4]uint32{uint32(o), uint32(len(y.veri)), 0, 0}) // RVA (yeniden konumlanır), boyut
		o += (len(y.veri) + 7) &^ 7
	}
	for _, y := range yapraklar {
		b.Write(y.veri)
		for b.Len()%8 != 0 {
			b.WriteByte(0)
		}
	}
	bolum := b.Bytes()

	// COFF nesnesi
	var c bytes.Buffer
	basBoy := 20 + 40
	bolumOfs := basBoy
	relOfs := bolumOfs + len(bolum)
	symOfs := relOfs + 10*len(konumlar)
	binary.Write(&c, le, uint16(0x8664))
	binary.Write(&c, le, uint16(1))
	binary.Write(&c, le, uint32(0))
	binary.Write(&c, le, uint32(symOfs))
	binary.Write(&c, le, uint32(1))
	binary.Write(&c, le, uint16(0))
	binary.Write(&c, le, uint16(0))
	c.WriteString(".rsrc\x00\x00\x00")
	binary.Write(&c, le, uint32(0))
	binary.Write(&c, le, uint32(0))
	binary.Write(&c, le, uint32(len(bolum)))
	binary.Write(&c, le, uint32(bolumOfs))
	binary.Write(&c, le, uint32(relOfs))
	binary.Write(&c, le, uint32(0))
	binary.Write(&c, le, uint16(len(konumlar)))
	binary.Write(&c, le, uint16(0))
	binary.Write(&c, le, uint32(0x40000040)) // INITIALIZED_DATA | MEM_READ
	c.Write(bolum)
	for _, k := range konumlar {
		binary.Write(&c, le, k)         // adres
		binary.Write(&c, le, uint32(0)) // sembol 0
		binary.Write(&c, le, uint16(3)) // IMAGE_REL_AMD64_ADDR32NB
	}
	c.WriteString(".rsrc\x00\x00\x00")
	binary.Write(&c, le, uint32(0))
	binary.Write(&c, le, uint16(1))
	binary.Write(&c, le, uint16(0))
	c.WriteByte(3) // STATIC
	c.WriteByte(0)
	binary.Write(&c, le, uint32(4)) // dize tablosu boyutu
	if err := os.WriteFile(os.Args[2], c.Bytes(), 0o644); err != nil {
		panic(err)
	}
}
