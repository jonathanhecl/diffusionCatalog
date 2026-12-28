package metadata

import (
	"encoding/binary"
	"io"
	"os"
)

// ExtractJPEGEXIFPayloads scans JPEG markers to extract APP1 EXIF segment payloads.
func ExtractJPEGEXIFPayloads(data []byte) [][]byte {
	var payloads [][]byte
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return payloads
	}

	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			break
		}
		// Skip padding FF bytes if any
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			break
		}
		marker := data[pos]
		pos++

		if marker == 0xD8 { // SOI
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // SOS (Start of Scan) or EOI
			break
		}
		if pos+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			break
		}

		segData := data[pos+2 : pos+segLen]
		if marker == 0xE1 { // APP1
			if len(segData) >= 6 && string(segData[:6]) == "Exif\x00\x00" {
				payloads = append(payloads, segData[6:])
			} else {
				payloads = append(payloads, segData)
			}
		}

		pos += segLen
	}
	return payloads
}

// ExtractJPEGEXIFFromFile streams JPEG marker headers from disk and extracts only APP1 EXIF payloads.
func ExtractJPEGEXIFFromFile(path string) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var payloads [][]byte
	var soi [2]byte
	if _, err := io.ReadFull(f, soi[:]); err != nil {
		return payloads, nil
	}
	if soi[0] != 0xFF || soi[1] != 0xD8 {
		return payloads, nil
	}

	var b [1]byte
	var lenBuf [2]byte
	for {
		if _, err := io.ReadFull(f, b[:]); err != nil || b[0] != 0xFF {
			break
		}
		// Skip padding 0xFF bytes
		for b[0] == 0xFF {
			if _, err := io.ReadFull(f, b[:]); err != nil {
				return payloads, nil
			}
		}
		marker := b[0]
		if marker == 0xD8 { // SOI
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // SOS or EOI
			break
		}
		if _, err := io.ReadFull(f, lenBuf[:]); err != nil {
			break
		}
		segLen := int(binary.BigEndian.Uint16(lenBuf[:]))
		if segLen < 2 {
			break
		}
		payloadLen := segLen - 2
		if marker == 0xE1 { // APP1
			segData := make([]byte, payloadLen)
			if _, err := io.ReadFull(f, segData); err != nil {
				break
			}
			if len(segData) >= 6 && string(segData[:6]) == "Exif\x00\x00" {
				payloads = append(payloads, segData[6:])
			} else {
				payloads = append(payloads, segData)
			}
		} else {
			if _, err := f.Seek(int64(payloadLen), io.SeekCurrent); err != nil {
				break
			}
		}
	}
	return payloads, nil
}
