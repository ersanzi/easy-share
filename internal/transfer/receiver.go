package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"easyshare/internal/task"
)

type ReceiverOptions struct {
	Host            string
	Port            int
	ReceiveDir      string
	Tasks           *task.Store
	OnUpdate        func(task.Task)
	OnReady         func()
	receiptInterval time.Duration
	beforeCommit    func(context.Context) error
}
type pending struct {
	connection net.Conn
	metadata   Metadata
	taskID     string
	timer      *time.Timer
	ctx        context.Context
}
type Receiver struct {
	options     ReceiverOptions
	mutex       sync.Mutex
	pending     map[string]pending
	listener    net.Listener
	connections chan struct{}
}

func NewReceiver(options ReceiverOptions) *Receiver {
	return &Receiver{options: options, pending: make(map[string]pending), connections: make(chan struct{}, 32)}
}
func (receiver *Receiver) Start(ctx context.Context) error {
	listener, err := net.Listen("tcp", net.JoinHostPort(receiver.options.Host, strconv.Itoa(receiver.options.Port)))
	if err != nil {
		return err
	}
	receiver.listener = listener
	if receiver.options.OnReady != nil {
		receiver.options.OnReady()
	}
	go func() {
		<-ctx.Done()
		listener.Close()
		receiver.mutex.Lock()
		waiting := receiver.pending
		receiver.pending = make(map[string]pending)
		receiver.mutex.Unlock()
		for id, p := range waiting {
			if p.timer != nil {
				p.timer.Stop()
			}
			p.connection.Close()
			receiver.fail(id, ctx.Err())
		}
	}()
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case receiver.connections <- struct{}{}:
			var once sync.Once
			owned := cleanupConn{Conn: connection, stop: func() { once.Do(func() { <-receiver.connections }) }}
			go receiver.prepare(ctx, owned)
		default:
			connection.Close()
		}
	}
}
func (receiver *Receiver) prepare(ctx context.Context, connection net.Conn) {
	raw := connection
	stop := bindConnection(ctx, raw)
	connection = cleanupConn{Conn: raw, stop: stop}
	_ = connection.SetReadDeadline(time.Now().Add(10 * time.Second))
	var metadata Metadata
	if readMessage(connection, &metadata) != nil || metadata.TaskID == "" || metadata.FileSize < 0 {
		connection.Close()
		return
	}
	name, err := safeName(metadata.FileName)
	if err != nil {
		connection.Close()
		return
	}
	metadata.FileName = name
	created, err := receiver.options.Tasks.CreateLANExecution(task.Task{FileName: name, Kind: task.KindLANReceive, Direction: task.DirectionReceive, Peer: metadata.DeviceName, TotalBytes: metadata.FileSize, Status: task.StatusPending})
	if err != nil {
		connection.Close()
		return
	}
	connection = lanExecutionConn{Conn: connection, store: receiver.options.Tasks, id: created.ID}
	_ = connection.SetReadDeadline(time.Time{})
	receiver.mutex.Lock()
	if ctx.Err() != nil || len(receiver.pending) >= 100 {
		receiver.mutex.Unlock()
		connection.Close()
		receiver.fail(created.ID, fmt.Errorf("待确认任务已满"))
		return
	}
	receiver.pending[created.ID] = pending{connection: connection, metadata: metadata, taskID: created.ID, ctx: ctx}
	receiver.mutex.Unlock()
	timer := time.AfterFunc(60*time.Second, func() {
		receiver.mutex.Lock()
		value, ok := receiver.pending[created.ID]
		if ok {
			delete(receiver.pending, created.ID)
		}
		receiver.mutex.Unlock()
		if ok {
			value.connection.Close()
			receiver.fail(created.ID, fmt.Errorf("confirmation timed out"))
		}
	})
	receiver.mutex.Lock()
	if p, exists := receiver.pending[created.ID]; exists {
		p.timer = timer
		receiver.pending[created.ID] = p
	} else {
		timer.Stop()
	}
	receiver.mutex.Unlock()
	receiver.emit(created)
}
func (receiver *Receiver) Accept(id string) error {
	return receiver.acceptTo(id, "")
}

// AcceptTo accepts a transfer and saves it to a custom directory instead of the
// default ReceiveDir. If saveDir is empty, the default directory is used.
func (receiver *Receiver) AcceptTo(id, saveDir string) error {
	return receiver.acceptTo(id, saveDir)
}

func (receiver *Receiver) acceptTo(id, saveDir string) error {
	receiver.mutex.Lock()
	value, ok := receiver.pending[id]
	if ok {
		delete(receiver.pending, id)
		if value.timer != nil {
			value.timer.Stop()
		}
	}
	receiver.mutex.Unlock()
	if !ok {
		return task.ErrTaskNotFound
	}
	updated, err := receiver.options.Tasks.Update(id, func(value *task.Task) error { value.Status = task.StatusAccepted; return nil })
	if err != nil {
		value.connection.Close()
		return err
	}
	receiver.emit(updated)
	_ = value.connection.SetWriteDeadline(time.Now().Add(stallTimeout))
	if err := writeMessage(value.connection, response{Allowed: true, Receipt: value.metadata.Receipt, ReceiptProgress: value.metadata.Receipt && value.metadata.ReceiptProgress}); err != nil {
		value.connection.Close()
		receiver.fail(id, err)
		return err
	}
	go receiver.receive(value, saveDir)
	return nil
}

// SetReceiveDir updates the default receive directory at runtime.
func (receiver *Receiver) SetReceiveDir(dir string) {
	receiver.mutex.Lock()
	receiver.options.ReceiveDir = dir
	receiver.mutex.Unlock()
}
func (receiver *Receiver) Reject(id string) error {
	receiver.mutex.Lock()
	value, ok := receiver.pending[id]
	if ok {
		delete(receiver.pending, id)
		if value.timer != nil {
			value.timer.Stop()
		}
	}
	receiver.mutex.Unlock()
	if !ok {
		return task.ErrTaskNotFound
	}
	_ = value.connection.SetWriteDeadline(time.Now().Add(stallTimeout))
	_ = writeMessage(value.connection, response{Allowed: false, Error: "rejected"})
	value.connection.Close()
	updated, err := receiver.options.Tasks.Update(id, func(value *task.Task) error { value.Status = task.StatusRejected; return nil })
	receiver.emit(updated)
	return err
}
func (receiver *Receiver) receive(value pending, saveDir string) {
	defer value.connection.Close()
	committed := false
	ctx, cancel := context.WithCancel(value.ctx)
	defer cancel()
	finish := func(success bool) {
		if value.metadata.Receipt {
			_ = writeMessage(value.connection, response{Allowed: success, Error: receiptError(success)})
		}
	}
	defer func() {
		finish(committed)
	}()
	value.connection = boundedConn{Conn: value.connection}
	receiver.mutex.Lock()
	targetDir := receiver.options.ReceiveDir
	receiver.mutex.Unlock()
	if saveDir != "" {
		targetDir = saveDir
	}
	_ = os.MkdirAll(targetDir, 0o755)
	// 文件夹传输：FileName 是目录名，实际接收的是 zip 流
	isFolder := value.metadata.Kind == KindFolder
	wireName := value.metadata.FileName
	if isFolder {
		wireName = value.metadata.FileName + ".zip"
	}
	file, err := os.CreateTemp(targetDir, ".easyshare-*.part")
	if err != nil {
		receiver.fail(value.taskID, err)
		return
	}
	temporary := file.Name()
	updated, err := receiver.options.Tasks.Update(value.taskID, func(value *task.Task) error { value.Status = task.StatusRunning; return nil })
	if err != nil {
		file.Close()
		os.Remove(temporary)
		receiver.fail(value.taskID, err)
		return
	}
	receiver.emit(updated)

	// 带节流和速度计算的进度写入器
	var lastTime = time.Now()
	var lastBytes int64
	writer := &progressWriter{writer: file, total: value.metadata.FileSize, update: func(count int64) error {
		now := time.Now()
		if now.Sub(lastTime) < 100*time.Millisecond && count != value.metadata.FileSize {
			return nil
		}
		elapsed := now.Sub(lastTime).Seconds()
		speed := 0.0
		if elapsed > 0 {
			speed = float64(count-lastBytes) / elapsed
		}
		current, err := receiver.options.Tasks.Update(value.taskID, func(value *task.Task) error {
			value.TransferredBytes = count
			value.Speed = speed
			return nil
		})
		if err != nil {
			return err
		}
		receiver.emit(current)
		lastBytes = count
		lastTime = now
		return nil
	}}
	_, copyErr := io.CopyN(writer, value.connection, value.metadata.FileSize)
	if copyErr == nil && value.metadata.Receipt && value.metadata.ReceiptProgress {
		finish = startReceiptPump(ctx, cancel, value.connection, receiver.options.receiptInterval)
	}
	syncErr := file.Sync()
	closeErr := file.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		os.Remove(temporary)
		receiver.fail(value.taskID, errors.Join(copyErr, syncErr, closeErr))
		return
	}
	defer os.Remove(temporary)
	// 文件夹传输：解压 zip 到同名目录，删除 zip 文件
	finalPath := ""
	if isFolder {
		folderName := value.metadata.FileName
		folderDest, dirErr := os.MkdirTemp(targetDir, ".easyshare-folder-*")
		if dirErr != nil {
			receiver.fail(value.taskID, dirErr)
			return
		}
		if err := unzipToContext(ctx, temporary, folderDest); err != nil {
			os.RemoveAll(folderDest)
			receiver.fail(value.taskID, err)
			return
		}
		defer os.RemoveAll(folderDest)
		if receiver.options.beforeCommit != nil {
			if err = receiver.options.beforeCommit(ctx); err != nil {
				receiver.fail(value.taskID, err)
				return
			}
		}
		if err = ctx.Err(); err != nil {
			receiver.fail(value.taskID, err)
			return
		}
		finalPath, err = commitFileContext(ctx, folderDest, targetDir, folderName)
		if err != nil {
			receiver.fail(value.taskID, err)
			return
		}
	} else {
		if receiver.options.beforeCommit != nil {
			if err = receiver.options.beforeCommit(ctx); err != nil {
				receiver.fail(value.taskID, err)
				return
			}
		}
		if err = ctx.Err(); err != nil {
			receiver.fail(value.taskID, err)
			return
		}
		finalPath, err = commitFileContext(ctx, temporary, targetDir, wireName)
		if err != nil {
			receiver.fail(value.taskID, err)
			return
		}
	}
	// 已发布的完整文件在回执持久化失败时保留，避免误删外部随后添加的正文。
	updated, err = receiver.options.Tasks.CompleteLANReceive(value.taskID, finalPath)
	if err != nil {
		receiver.fail(value.taskID, err)
		return
	}
	committed = true
	receiver.emit(updated)
}
func (receiver *Receiver) fail(id string, err error) {
	updated, persistErr := receiver.options.Tasks.Update(id, func(value *task.Task) error { value.Status = task.StatusFailed; value.Error = err.Error(); return nil })
	if persistErr != nil {
		log.Printf("LAN task %s failed to persist terminal status: %v", id, persistErr)
		return
	}
	receiver.emit(updated)
}
func (receiver *Receiver) emit(value task.Task) {
	if receiver.options.OnUpdate != nil && value.ID != "" {
		receiver.options.OnUpdate(value)
	}
}

type progressWriter struct {
	writer       io.Writer
	count, total int64
	update       func(int64) error
}

func (writer *progressWriter) Write(data []byte) (int, error) {
	count, err := writer.writer.Write(data)
	writer.count += int64(count)
	if err == nil {
		err = writer.update(writer.count)
	}
	return count, err
}

var _ = fmt.Sprintf
