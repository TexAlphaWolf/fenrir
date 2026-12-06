package audio

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func TestReadOpusPacketsFromFile(t *testing.T) {
	f, err := os.Open("testdata/tone.ogg") // 1 s, 48 kHz, 20 ms frames, made with ffmpeg
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	packets, err := ReadOpusPackets(f)
	if err != nil {
		t.Fatal(err)
	}
	// 1 second of 20 ms frames is 50 packets; encoders may add one for padding.
	if len(packets) < 50 || len(packets) > 52 {
		t.Fatalf("got %d packets, want about 50", len(packets))
	}
	for i, p := range packets {
		if len(p) == 0 {
			t.Fatalf("packet %d is empty", i)
		}
		if isOpusHeader(p) {
			t.Fatalf("packet %d is a header packet", i)
		}
	}
}

// page builds a minimal Ogg page; the CRC is not checked by the reader.
func page(continued bool, segments []int, body []byte) []byte {
	var b bytes.Buffer
	b.WriteString("OggS")
	b.WriteByte(0)
	flags := byte(0)
	if continued {
		flags = 1
	}
	b.WriteByte(flags)
	b.Write(make([]byte, 20)) // granule, serial, sequence, crc
	b.WriteByte(byte(len(segments)))
	for _, s := range segments {
		b.WriteByte(byte(s))
	}
	b.Write(body)
	return b.Bytes()
}

func TestPacketAcrossPages(t *testing.T) {
	big := bytes.Repeat([]byte{0xAB}, 300) // 255 + 45 bytes, split over two pages
	stream := append(page(false, []int{255}, big[:255]), page(true, []int{45, 3}, append(big[255:], 1, 2, 3))...)

	packets, err := ReadOpusPackets(bytes.NewReader(stream))
	if err != nil {
		t.Fatal(err)
	}
	if len(packets) != 2 {
		t.Fatalf("got %d packets, want 2", len(packets))
	}
	if !bytes.Equal(packets[0], big) {
		t.Fatal("first packet was not reassembled across pages")
	}
	if !bytes.Equal(packets[1], []byte{1, 2, 3}) {
		t.Fatalf("second packet = %v", packets[1])
	}
}

func TestNotOgg(t *testing.T) {
	_, err := ReadOpusPackets(bytes.NewReader([]byte("RIFF....WAVEfmt ")))
	if !errors.Is(err, ErrNotOgg) {
		t.Fatalf("got %v, want ErrNotOgg", err)
	}
	_, err = ReadOpusPackets(bytes.NewReader(nil))
	if !errors.Is(err, ErrNotOgg) {
		t.Fatalf("empty stream: got %v, want ErrNotOgg", err)
	}
}
