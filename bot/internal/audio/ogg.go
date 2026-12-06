// Package audio extracts Opus packets from an Ogg stream, ready to send to Discord.
//
// The TTS service returns Ogg/Opus at 48 kHz in 20 ms frames, which is exactly
// what a Discord voice connection expects, so packets are passed through without
// decoding or re-encoding.
package audio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

const (
	pageHeaderSize = 27
	maxPacketSize  = 1 << 16 // a 20 ms Opus frame is a few hundred bytes; anything larger is corrupt
)

var (
	capturePattern = []byte("OggS")

	// ErrNotOgg is returned when the stream does not start with an Ogg page.
	ErrNotOgg = errors.New("audio: not an Ogg stream")
)

// ReadOpusPackets reads a whole Ogg/Opus stream and returns its audio packets,
// skipping the OpusHead and OpusTags header packets.
func ReadOpusPackets(r io.Reader) ([][]byte, error) {
	var (
		packets [][]byte
		partial []byte // packet continuing across pages
		first   = true
		header  = make([]byte, pageHeaderSize)
	)

	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if errors.Is(err, io.EOF) && !first {
				break
			}
			if first {
				return nil, ErrNotOgg
			}
			return nil, fmt.Errorf("audio: read page header: %w", err)
		}
		if !bytes.Equal(header[:4], capturePattern) {
			return nil, ErrNotOgg
		}
		if header[4] != 0 {
			return nil, fmt.Errorf("audio: unsupported Ogg version %d", header[4])
		}
		first = false

		continued := header[5]&0x01 != 0
		segmentCount := int(header[26])
		lacing := make([]byte, segmentCount)
		if _, err := io.ReadFull(r, lacing); err != nil {
			return nil, fmt.Errorf("audio: read segment table: %w", err)
		}
		bodySize := 0
		for _, l := range lacing {
			bodySize += int(l)
		}
		body := make([]byte, bodySize)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, fmt.Errorf("audio: read page body: %w", err)
		}

		if !continued {
			partial = nil
		}

		offset := 0
		for _, l := range lacing {
			partial = append(partial, body[offset:offset+int(l)]...)
			offset += int(l)
			if len(partial) > maxPacketSize {
				return nil, errors.New("audio: packet too large")
			}
			// A lacing value below 255 ends the packet.
			if l < 255 {
				if !isOpusHeader(partial) {
					packets = append(packets, partial)
				}
				partial = nil
			}
		}
	}
	return packets, nil
}

func isOpusHeader(packet []byte) bool {
	return bytes.HasPrefix(packet, []byte("OpusHead")) || bytes.HasPrefix(packet, []byte("OpusTags"))
}
