package transfer

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

const maxMetadata = 64 * 1024

// 传输类型常量：Kind 为空或 "file" 表示普通文件，"folder" 表示打包的文件夹
const (
	KindFile   = "file"
	KindFolder = "folder"
)

type Metadata struct {
	TaskID          string `json:"taskId"`
	FileName        string `json:"fileName"`
	FileSize        int64  `json:"fileSize"`
	DeviceID        string `json:"deviceId"`
	DeviceName      string `json:"deviceName"`
	Kind            string `json:"kind,omitempty"`
	Receipt         bool   `json:"receipt,omitempty"`
	ReceiptProgress bool   `json:"receiptProgress,omitempty"`
}
type response struct {
	Allowed         bool   `json:"allowed"`
	Error           string `json:"error,omitempty"`
	Receipt         bool   `json:"receipt,omitempty"`
	ReceiptProgress bool   `json:"receiptProgress,omitempty"`
	Processing      bool   `json:"processing,omitempty"`
}

func writeMessage(writer io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxMetadata {
		return errors.New("metadata too large")
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if err = writeFull(writer, header[:]); err != nil {
		return err
	}
	return writeFull(writer, data)
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
func readMessage(reader io.Reader, value any) error {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > maxMetadata {
		return errors.New("invalid metadata size")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(reader, data); err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}
