// Package main implements a Chrome Native Messaging host that reads a Thai
// national ID card (บัตรประชาชน) through a PC/SC smart card reader and returns
// ONLY the holder's full name and address back to the extension.
//
// Communication with Chrome uses the standard Native Messaging protocol over
// stdin/stdout:
//
//	request : 4-byte little-endian length + UTF-8 JSON
//	response: 4-byte little-endian length + UTF-8 JSON
//
// This host supports two commands:
//
//	{"command":"ping"}  -> {"success":true,"pong":true}   (install check)
//	{"command":"read"}  -> {"success":true,"data":{name,address}}
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ebfe/scard"
)

// ---------------------------------------------------------------------------
// Native Messaging protocol (stdin/stdout)
// ---------------------------------------------------------------------------

func readMessage(r io.Reader) ([]byte, error) {
	var length uint32
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return nil, err
	}
	if length > 1_000_000 {
		return nil, errors.New("ข้อความใหญ่เกินไป")
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func writeMessage(w io.Writer, v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := binary.Write(&out, binary.LittleEndian, uint32(len(data))); err != nil {
		return err
	}
	out.Write(data)
	_, err = w.Write(out.Bytes())
	return err
}

// ---------------------------------------------------------------------------
// Data schema returned to the extension
// ---------------------------------------------------------------------------

// CardData holds only the fields this project needs: name + address.
type CardData struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Response is the JSON envelope sent back over stdout.
type Response struct {
	Success bool      `json:"success"`
	Data    *CardData `json:"data,omitempty"`
	Error   string    `json:"error,omitempty"`
	Pong    bool      `json:"pong,omitempty"`
}

// ---------------------------------------------------------------------------
// APDU commands (Thai national ID card)
// ---------------------------------------------------------------------------

const (
	apduSelect  = "00 A4 04 00 08 A0 00 00 00 54 48 00 01" // เลือก applet บัตรประชาชน
	apduName    = "80 B0 00 11 02 00 64"                   // ชื่อ-นามสกุล (100 bytes)
	apduAddress = "80 B0 15 79 02 00 64"                   // ที่อยู่ (100 bytes)
)

func hexToBytes(s string) ([]byte, error) {
	fields := strings.Fields(s)
	out := make([]byte, 0, len(fields))
	for _, f := range fields {
		var b byte
		if _, err := fmt.Sscanf(f, "%02x", &b); err != nil {
			return nil, fmt.Errorf("แปลง hex ไม่ได้: %q", f)
		}
		out = append(out, b)
	}
	return out, nil
}

// splitResponse แยก response ออกเป็น data + SW1 + SW2 (ตัด 2 byte ท้ายทิ้ง)
func splitResponse(resp []byte) ([]byte, byte, byte, error) {
	if len(resp) < 2 {
		return nil, 0, 0, errors.New("บัตรตอบกลับสั้นเกินไป")
	}
	sw1 := resp[len(resp)-2]
	sw2 := resp[len(resp)-1]
	return resp[:len(resp)-2], sw1, sw2, nil
}

// getResponsePrefix เลือก prefix ของคำสั่ง GET RESPONSE ตาม ATR ของบัตร
// บัตรรุ่นใหม่ ATR ขึ้นต้น 3B 67 / 3B 9F → ใช้ 00 C0 00 01, รุ่นเก่า → 00 C0 00 00
func getResponsePrefix(atr []byte) []byte {
	if len(atr) >= 2 && atr[0] == 0x3B && (atr[1] == 0x67 || atr[1] == 0x9F) {
		return []byte{0x00, 0xC0, 0x00, 0x01}
	}
	return []byte{0x00, 0xC0, 0x00, 0x00}
}

func otherPrefix(prefix []byte) []byte {
	if prefix[3] == 0x01 {
		return []byte{0x00, 0xC0, 0x00, 0x00}
	}
	return []byte{0x00, 0xC0, 0x00, 0x01}
}

// readBinary อ่านข้อมูล 1 ชุด: ส่ง APDU แล้วถ้าบัตรตอบ 61 XX ก็ GET RESPONSE
func readBinary(card *scard.Card, apdu []byte, atr []byte) ([]byte, error) {
	resp, err := card.Transmit(apdu)
	if err != nil {
		return nil, err
	}
	data, sw1, sw2, err := splitResponse(resp)
	if err != nil {
		return nil, err
	}
	if sw1 == 0x90 && sw2 == 0x00 {
		return data, nil
	}
	if sw1 == 0x61 {
		// บัตรบอกว่า "มีข้อมูลอีก ให้ GET RESPONSE"
		prefixes := [][]byte{getResponsePrefix(atr), otherPrefix(getResponsePrefix(atr))}
		for _, prefix := range prefixes {
			gr := append(append([]byte{}, prefix...), sw2)
			resp2, err2 := card.Transmit(gr)
			if err2 != nil {
				continue
			}
			data2, s1, s2, err3 := splitResponse(resp2)
			if err3 != nil {
				continue
			}
			if s1 == 0x90 && s2 == 0x00 {
				return data2, nil
			}
			if s1 == 0x6C {
				// ความยาว (Le) ผิด → ใช้ค่าที่บัตรแนะนำ
				gr = append(append([]byte{}, prefix...), s2)
				resp3, err4 := card.Transmit(gr)
				if err4 != nil {
					continue
				}
				data3, s3, s4, err5 := splitResponse(resp3)
				if err5 != nil {
					continue
				}
				if s3 == 0x90 && s4 == 0x00 {
					return data3, nil
				}
			}
		}
		return nil, errors.New("GET RESPONSE ไม่สำเร็จ")
	}
	return nil, fmt.Errorf("บัตรตอบกลับผิดปกติ (SW1=%02X SW2=%02X)", sw1, sw2)
}

// ---------------------------------------------------------------------------
// decode + parse
// ---------------------------------------------------------------------------

// decodeTIS620 แปลงรหัสตัวอักษรไทย TIS-620 (Windows-874) เป็น UTF-8
func decodeTIS620(data []byte) string {
	runes := make([]rune, 0, len(data))
	for _, b := range data {
		if b >= 0xA1 && b <= 0xFB {
			runes = append(runes, rune(0x0E00+int(b)-0xA0))
		} else {
			runes = append(runes, rune(b))
		}
	}
	return string(runes)
}

// parseName แยก "คำนำหน้า#ชื่อ#ชื่อกลาง#นามสกุล" → รวมเป็นชื่อเต็ม
func parseName(raw string) string {
	fields := strings.Split(raw, "#")
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" {
			parts = append(parts, f)
		}
	}
	return strings.Join(parts, " ")
}

// joinPart ต่อส่วนของที่อยู่พร้อมเติมคำนำหน้า (กันคำนำหน้าซ้ำ)
func joinPart(prefix, value string, out *[]string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	label := strings.TrimSpace(prefix)
	if label != "" && strings.Contains(value, label) {
		*out = append(*out, value)
		return
	}
	if label != "" {
		*out = append(*out, label+value)
		return
	}
	*out = append(*out, value)
}

// parseAddress แยก "บ้านเลขที่#หมู่#ซอย#ถนน#ตำบล#อำเภอ#จังหวัด" → เป็นข้อความที่อยู่
func parseAddress(raw string) string {
	fields := strings.Split(raw, "#")

	padded := make([]string, 7)
	for i := 0; i < 7; i++ {
		if i < len(fields) {
			padded[i] = strings.TrimSpace(fields[i])
		}
	}
	houseNo, moo, soi, road := padded[0], padded[1], padded[2], padded[3]
	tambon, amphoe, province := padded[4], padded[5], padded[6]

	isBKK := strings.Contains(province, "กรุงเทพ") || strings.Contains(province, "กทม")
	tambonLabel := "ตำบล"
	amphoeLabel := "อำเภอ"
	if isBKK {
		tambonLabel = "แขวง"
		amphoeLabel = "เขต"
	}

	var parts []string
	joinPart("", houseNo, &parts)
	joinPart("หมู่ ", moo, &parts)
	joinPart("ซอย ", soi, &parts)
	joinPart("ถนน ", road, &parts)
	joinPart(tambonLabel+" ", tambon, &parts)
	joinPart(amphoeLabel+" ", amphoe, &parts)
	joinPart("จังหวัด ", province, &parts)

	return strings.Join(parts, " ")
}

// ---------------------------------------------------------------------------
// card reading flow
// ---------------------------------------------------------------------------

func readCard() (*CardData, error) {
	ctx, err := scard.EstablishContext()
	if err != nil {
		return nil, errors.New("เปิดบริการ PC/SC ไม่ได้ (เสียบเครื่องอ่านบัตรแล้วหรือยัง?)")
	}
	defer ctx.Release()

	readers, err := ctx.ListReaders()
	if err != nil {
		return nil, errors.New("หาเครื่องอ่านบัตรไม่พบ: " + err.Error())
	}
	if len(readers) == 0 {
		return nil, errors.New("ไม่พบเครื่องอ่านบัตรประชาชน กรุณาเสียบเครื่องอ่านก่อน")
	}

	card, err := ctx.Connect(readers[0], scard.ShareShared, scard.ProtocolAny)
	if err != nil {
		return nil, errors.New("ต่อการ์ดไม่ได้ กรุณาเสียบบัตรประชาชนให้แนบเครื่องอ่าน: " + err.Error())
	}
	defer card.Disconnect(scard.LeaveCard)

	atr := []byte{}
	if status, serr := card.Status(); serr == nil {
		atr = status.Atr
	}

	// เลือก applet ของบัตรประชาชน
	selectAPDU, err := hexToBytes(apduSelect)
	if err != nil {
		return nil, err
	}
	if _, err := card.Transmit(selectAPDU); err != nil {
		return nil, errors.New("การ์ดใบนี้ไม่ใช่บัตรประชาชนไทย (หรือเสียบบัตรไม่ตรง): " + err.Error())
	}

	nameAPDU, err := hexToBytes(apduName)
	if err != nil {
		return nil, err
	}
	nameRaw, err := readBinary(card, nameAPDU, atr)
	if err != nil {
		return nil, errors.New("อ่านชื่อจากบัตรไม่สำเร็จ: " + err.Error())
	}

	addrAPDU, err := hexToBytes(apduAddress)
	if err != nil {
		return nil, err
	}
	addrRaw, err := readBinary(card, addrAPDU, atr)
	if err != nil {
		return nil, errors.New("อ่านที่อยู่จากบัตรไม่สำเร็จ: " + err.Error())
	}

	name := parseName(decodeTIS620(nameRaw))
	address := parseAddress(decodeTIS620(addrRaw))

	if name == "" && address == "" {
		return nil, errors.New("อ่านข้อมูลจากบัตรได้ว่างเปล่า ลองเสียบบัตรใหม่ให้แนบสนิท")
	}

	return &CardData{Name: name, Address: address}, nil
}

// ---------------------------------------------------------------------------
// entry point
// ---------------------------------------------------------------------------

func main() {
	// ข้อมูลเข้า/ออกเป็น byte ล้วน ไม่อ่าน console
	msg, err := readMessage(os.Stdin)
	if err != nil {
		os.Exit(0) // ไม่ใช่ native messaging → ปิดเงียบ ๆ
	}

	var req struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(msg, &req)

	switch req.Command {
	case "ping":
		_ = writeMessage(os.Stdout, Response{Success: true, Pong: true})
	default:
		data, err := readCard()
		if err != nil {
			_ = writeMessage(os.Stdout, Response{Success: false, Error: err.Error()})
			return
		}
		_ = writeMessage(os.Stdout, Response{Success: true, Data: data})
	}
}
