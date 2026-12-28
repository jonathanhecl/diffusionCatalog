package metadata

import (
	"encoding/binary"
	"io"
	"os"
)

// ExtractWebPEXIFPayloads scans RIFF WebP chunks to locate and extract EXIF chunk payload.
func ExtractWebPEXIFPayloads(data []byte) [][]byte {
	var payloads [][]byte
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return payloads
	}

	pos := 12
	for pos+8 <= len(data) {
		fourcc := string(data[pos : pos+4])
		chunkLen := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		if pos+8+chunkLen > len(data) {
			break
		}

		chunk := data[pos+8 : pos+8+chunkLen]
		if fourcc == "EXIF" {
			if len(chunk) >= 6 && string(chunk[:6]) == "Exif\x00\x00" {
				payloads = append(payloads, chunk[6:])
			} else {
				payloads = append(payloads, chunk)
			}
		}

		// RIFF chunks are padded to even byte length
		pos += 8 + chunkLen + (chunkLen & 1)
	}

	return payloads
}

// ExtractWebPEXIFFromFile streams RIFF WebP chunk headers from disk and reads only EXIF chunks.
func ExtractWebPEXIFFromFile(path string) ([][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var payloads [][]byte
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return payloads, nil
	}
	if string(hdr[:4]) != "RIFF" || string(hdr[8:12]) != "WEBP" {
		return payloads, nil
	}

	var chdr [8]byte
	for {
		if _, err := io.ReadFull(f, chdr[:]); err != nil {
			break
		}
		fourcc := string(chdr[:4])
		chunkLen := int64(binary.LittleEndian.Uint32(chdr[4:8]))
		pad := chunkLen & 1

		if fourcc == "EXIF" {
			if chunkLen > 64*1024*1024 {
				break
			}
			chunk := make([]byte, chunkLen)
			if _, err := io.ReadFull(f, chunk); err != nil {
				break
			}
			if len(chunk) >= 6 && string(chunk[:6]) == "Exif\x00\x00" {
				payloads = append(payloads, chunk[6:])
			} else {
				payloads = append(payloads, chunk)
			}
			if pad > 0 {
				if _, err := f.Seek(pad, io.SeekCurrent); err != nil {
					break
				}
			}
		} else {
			if _, err := f.Seek(chunkLen+pad, io.SeekCurrent); err != nil {
				break
			}
		}
	}

	return payloads, nil
}
