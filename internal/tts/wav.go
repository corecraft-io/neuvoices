package tts

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
)

// DecodeWAV 解析 WAV（PCM 8/16/24/32-bit 或 IEEE float 32/64-bit），混为单声道 float32 [-1,1]。
func DecodeWAV(data []byte) (samples []float32, sampleRate int, err error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, 0, errors.New("不是有效的 WAV 文件（缺少 RIFF/WAVE 头）")
	}

	var (
		formatTag   uint16
		channels    int
		bits        int
		rate        int
		dataPayload []byte
	)
	pos := 12
	for pos+8 <= len(data) {
		id := string(data[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		body := pos + 8
		if size < 0 || body+size > len(data) {
			// 有些文件 data 段大小不准，尽量用剩余长度
			if id == "data" {
				size = len(data) - body
			} else {
				break
			}
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return nil, 0, errors.New("WAV fmt 段过短")
			}
			formatTag = binary.LittleEndian.Uint16(data[body : body+2])
			channels = int(binary.LittleEndian.Uint16(data[body+2 : body+4]))
			rate = int(binary.LittleEndian.Uint32(data[body+4 : body+8]))
			bits = int(binary.LittleEndian.Uint16(data[body+14 : body+16]))
			if formatTag == 0xFFFE && size >= 40 {
				formatTag = binary.LittleEndian.Uint16(data[body+24 : body+26])
			}
		case "data":
			dataPayload = data[body : body+size]
		}
		pos = body + size
		if size%2 == 1 {
			pos++
		}
	}

	if channels < 1 {
		return nil, 0, errors.New("WAV 缺少 fmt 段或声道数无效")
	}
	if rate < 8000 || rate > 192000 {
		return nil, 0, fmt.Errorf("采样率需在 8000~192000Hz 之间，实际 %d", rate)
	}
	if dataPayload == nil {
		return nil, 0, errors.New("WAV 缺少 data 段")
	}
	bytesPerSample := bits / 8
	if bytesPerSample < 1 {
		return nil, 0, fmt.Errorf("不支持的位深 %d", bits)
	}
	blockAlign := bytesPerSample * channels
	frames := len(dataPayload) / blockAlign
	out := make([]float32, frames)

	for i := 0; i < frames; i++ {
		base := i * blockAlign
		var sum float64
		for ch := 0; ch < channels; ch++ {
			off := base + ch*bytesPerSample
			var v float64
			switch {
			case formatTag == 3 && bits == 32:
				v = float64(math.Float32frombits(binary.LittleEndian.Uint32(dataPayload[off : off+4])))
			case formatTag == 3 && bits == 64:
				v = math.Float64frombits(binary.LittleEndian.Uint64(dataPayload[off : off+8]))
			case formatTag == 1 && bits == 8:
				v = (float64(dataPayload[off]) - 128) / 128
			case formatTag == 1 && bits == 16:
				v = float64(int16(binary.LittleEndian.Uint16(dataPayload[off:off+2]))) / 32768
			case formatTag == 1 && bits == 24:
				b0, b1, b2 := uint32(dataPayload[off]), uint32(dataPayload[off+1]), uint32(dataPayload[off+2])
				u := b0 | b1<<8 | b2<<16
				if u&0x800000 != 0 {
					u |= 0xFF000000
				}
				v = float64(int32(u)) / 8388608
			case formatTag == 1 && bits == 32:
				v = float64(int32(binary.LittleEndian.Uint32(dataPayload[off:off+4]))) / 2147483648
			default:
				return nil, 0, fmt.Errorf("不支持的 WAV 编码（format=%d, bits=%d）", formatTag, bits)
			}
			sum += v
		}
		out[i] = float32(sum / float64(channels))
	}
	return out, rate, nil
}

func writeWAVHeader(f *os.File, sampleRate, dataBytes int) error {
	buf := make([]byte, 44)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataBytes))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // mono
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataBytes))
	_, err := f.WriteAt(buf, 0)
	return err
}

func floatToPCM16(samples []float32) []byte {
	out := make([]byte, len(samples)*2)
	for i, s := range samples {
		if s > 1 {
			s = 1
		} else if s < -1 {
			s = -1
		}
		v := int16(math.Round(float64(s) * 32767))
		binary.LittleEndian.PutUint16(out[i*2:], uint16(v))
	}
	return out
}

// EncodeWAV16 把 float32 采样编码为 16-bit PCM 单声道 WAV。
func EncodeWAV16(samples []float32, sampleRate int) []byte {
	pcm := floatToPCM16(samples)
	buf := make([]byte, 44+len(pcm))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+len(pcm)))
	copy(buf[0:4], "RIFF")
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(len(pcm)))
	copy(buf[44:], pcm)
	return buf
}

// WAVWriter 用于流式写 WAV：每块到达即追加 16-bit PCM，Close 时回填头部长度。
type WAVWriter struct {
	f         *os.File
	sampleRate int
	dataBytes int
}

// NewWAVWriter 创建并以 44 字节占位头打开文件。
func NewWAVWriter(path string, sampleRate int) (*WAVWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	w := &WAVWriter{f: f, sampleRate: sampleRate}
	if err := writeWAVHeader(f, sampleRate, 0); err != nil {
		f.Close()
		return nil, err
	}
	return w, nil
}

// Write 追加一块 float32 采样（转 16-bit PCM）。
func (w *WAVWriter) Write(samples []float32) error {
	if len(samples) == 0 {
		return nil
	}
	pcm := floatToPCM16(samples)
	if _, err := w.f.Write(pcm); err != nil {
		return err
	}
	w.dataBytes += len(pcm)
	return nil
}

// Close 回填头部长度并关闭文件。
func (w *WAVWriter) Close() error {
	if err := writeWAVHeader(w.f, w.sampleRate, w.dataBytes); err != nil {
		w.f.Close()
		return err
	}
	return w.f.Close()
}
