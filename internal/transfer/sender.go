package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"easyshare/internal/task"
)

type SendRequest struct {
	Address     string
	FilePath    string
	DeviceID    string
	DeviceName  string
	PeerName    string
	BatchID     string
	Tasks       *task.Store
	OnUpdate    func(task.Task)
	idleTimeout time.Duration
}

func Send(ctx context.Context, request SendRequest) error {
	// 判断是否为文件夹传输：打包为 zip 后走同一管线
	sendPath := request.FilePath
	kind := KindFile
	displayName := filepath.Base(request.FilePath)
	info, err := os.Stat(request.FilePath)
	if err != nil {
		return err
	}
	if info.IsDir() {
		kind = KindFolder
		tempPath, _, zipErr := zipFolderContext(ctx, request.FilePath)
		if zipErr != nil {
			return zipErr
		}
		defer os.Remove(tempPath)
		sendPath = tempPath
	}
	file, err := os.Open(sendPath)
	if err != nil {
		return err
	}
	defer file.Close()
	fileInfo, err := file.Stat()
	if err != nil {
		return err
	}
	created, err := request.Tasks.CreateLANExecution(task.Task{FileName: displayName, LocalPath: request.FilePath, Kind: task.KindLANSend, Direction: task.DirectionSend, Peer: request.PeerName, BatchID: request.BatchID, TotalBytes: fileInfo.Size(), Status: task.StatusPending})
	if err != nil {
		return err
	}
	defer request.Tasks.EndLANExecution(created.ID)
	emit := func(value task.Task) {
		if request.OnUpdate != nil && value.ID != "" {
			request.OnUpdate(value)
		}
	}
	emit(created)
	fail := func(cause error) error {
		updated, persistErr := request.Tasks.Update(created.ID, func(value *task.Task) error {
			value.Status = task.StatusFailed
			value.Error = cause.Error()
			return nil
		})
		emit(updated)
		return errors.Join(cause, persistErr)
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "tcp", request.Address)
	if err != nil {
		return fail(err)
	}
	defer connection.Close()
	stop := bindConnection(ctx, connection)
	defer stop()
	_ = connection.SetDeadline(time.Now().Add(handshakeTimeout))
	if err := writeMessage(connection, Metadata{TaskID: created.ID, FileName: displayName, FileSize: fileInfo.Size(), DeviceID: request.DeviceID, DeviceName: request.DeviceName, Kind: kind, Receipt: true, ReceiptProgress: true}); err != nil {
		return fail(err)
	}
	var reply response
	if err := readMessage(connection, &reply); err != nil {
		return fail(err)
	}
	if !reply.Allowed {
		updated, err := request.Tasks.Update(created.ID, func(value *task.Task) error { value.Status = task.StatusRejected; return nil })
		if err != nil {
			return err
		}
		emit(updated)
		return nil
	}
	connection = boundedConn{Conn: connection, timeout: request.idleTimeout}
	updated, err := request.Tasks.Update(created.ID, func(value *task.Task) error { value.Status = task.StatusAccepted; return nil })
	if err != nil {
		return fail(err)
	}
	emit(updated)
	updated, err = request.Tasks.Update(created.ID, func(value *task.Task) error { value.Status = task.StatusRunning; return nil })
	if err != nil {
		return fail(err)
	}
	emit(updated)
	buffer := make([]byte, 256*1024)
	var sent int64
	last := time.Now()
	var lastBytes int64
	for {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		count, readErr := file.Read(buffer)
		if count > 0 {
			if sent+int64(count) > fileInfo.Size() {
				return fail(fmt.Errorf("源文件长度已变化"))
			}
			writeErr := writeFull(connection, buffer[:count])
			if writeErr != nil {
				return fail(writeErr)
			}
			sent += int64(count)
			if time.Since(last) > 100*time.Millisecond || sent == fileInfo.Size() {
				now := time.Now()
				elapsed := now.Sub(last).Seconds()
				speed := 0.0
				if elapsed > 0 {
					speed = float64(sent-lastBytes) / elapsed
				}
				updated, err = request.Tasks.Update(created.ID, func(value *task.Task) error {
					value.TransferredBytes = sent
					value.Speed = speed
					return nil
				})
				if err != nil {
					return fail(err)
				}
				emit(updated)
				lastBytes = sent
				last = now
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fail(readErr)
		}
	}
	if sent != fileInfo.Size() {
		return fail(io.ErrUnexpectedEOF)
	}
	if reply.Receipt {
		for {
			var committed response
			if err := readMessage(connection, &committed); err != nil {
				return fail(fmt.Errorf("等待接收落盘确认：%w", err))
			}
			if committed.Processing && reply.ReceiptProgress {
				continue
			}
			if !committed.Allowed {
				return fail(fmt.Errorf("接收失败：%s", committed.Error))
			}
			break
		}
	}
	updated, err = request.Tasks.Update(created.ID, func(value *task.Task) error {
		value.TransferredBytes = value.TotalBytes
		value.Status = task.StatusCompleted
		return nil
	})
	if err != nil {
		return err
	}
	emit(updated)
	return nil
}
