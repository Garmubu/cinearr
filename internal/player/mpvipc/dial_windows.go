//go:build windows

package mpvipc

import (
	"errors"
	"io"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The named pipe of mpv is opened for overlapped (asynchronous)
// operations. Opened by os.OpenFile it would be synchronous: Windows then
// runs one operation at a time on the handle, and a read waiting for mpv
// would hold every write back.

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procCreateEvent         = kernel32.NewProc("CreateEventW")
	procGetOverlappedResult = kernel32.NewProc("GetOverlappedResult")
	procCancelIoEx          = kernel32.NewProc("CancelIoEx")
)

const (
	errorBrokenPipe   = syscall.Errno(109)
	errorNoData       = syscall.Errno(232)
	errorNotConnected = syscall.Errno(233)

	// the server of the pipe may identify Cinearr, never act in its name
	securityIdentification = 0x00100000 | 0x00010000
)

func address(name string) string { return `\\.\pipe\` + name }

// pipe is the client end of a named pipe: one reader and one writer at the
// same time, each with its own operation.
type pipe struct {
	h    syscall.Handle
	r, w operation

	mu     sync.Mutex
	closed bool
	active sync.WaitGroup // reads and writes under way
	once   sync.Once
}

// operation is one direction of the pipe. Windows writes into ov and buf
// while the operation runs: both stay on the heap, in the pipe.
type operation struct {
	mu  sync.Mutex
	ov  syscall.Overlapped
	buf [32 << 10]byte
}

func dial(address string) (io.ReadWriteCloser, error) {
	name, err := syscall.UTF16PtrFromString(address)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED|securityIdentification, 0)
	if err != nil {
		return nil, err
	}
	p := &pipe{h: h}
	for _, op := range []*operation{&p.r, &p.w} {
		// manual reset event, not signalled
		ev, _, err := procCreateEvent.Call(0, 1, 0, 0)
		if ev == 0 {
			p.release()
			return nil, err
		}
		op.ov.HEvent = syscall.Handle(ev)
	}
	return p, nil
}

func (p *pipe) release() {
	_ = syscall.CloseHandle(p.h)
	for _, op := range []*operation{&p.r, &p.w} {
		if op.ov.HEvent != 0 {
			_ = syscall.CloseHandle(op.ov.HEvent)
		}
	}
}

// run starts an operation of n bytes of op.buf and waits for its end.
func (p *pipe) run(op *operation, n int, start func(h syscall.Handle, b []byte, done *uint32, ov *syscall.Overlapped) error) (int, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	p.active.Add(1)
	p.mu.Unlock()
	defer p.active.Done()
	op.ov = syscall.Overlapped{HEvent: op.ov.HEvent}
	err := start(p.h, op.buf[:n], nil, &op.ov)
	if err != nil && !errors.Is(err, syscall.ERROR_IO_PENDING) {
		return 0, err
	}
	var done uint32
	if ok, _, err := procGetOverlappedResult.Call(uintptr(p.h), uintptr(unsafe.Pointer(&op.ov)), uintptr(unsafe.Pointer(&done)), 1); ok == 0 {
		return int(done), err
	}
	return int(done), nil
}

func (p *pipe) Read(b []byte) (int, error) {
	p.r.mu.Lock()
	defer p.r.mu.Unlock()
	n, err := p.run(&p.r, min(len(b), len(p.r.buf)), syscall.ReadFile)
	switch {
	case errors.Is(err, errorBrokenPipe), errors.Is(err, errorNoData), errors.Is(err, errorNotConnected):
		return 0, io.EOF // mpv has gone
	case err != nil && !errors.Is(err, syscall.ERROR_MORE_DATA):
		return 0, err
	}
	return copy(b, p.r.buf[:n]), nil
}

func (p *pipe) Write(b []byte) (int, error) {
	p.w.mu.Lock()
	defer p.w.mu.Unlock()
	total := 0
	for total < len(b) {
		n := copy(p.w.buf[:], b[total:])
		n, err := p.run(&p.w, n, syscall.WriteFile)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// Close ends the operations under way, then closes the pipe.
func (p *pipe) Close() error {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		idle := make(chan struct{})
		go func() { p.active.Wait(); close(idle) }()
		for {
			// again until none is left: one may start just after the call
			_, _, _ = procCancelIoEx.Call(uintptr(p.h), 0)
			select {
			case <-idle:
				p.release()
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	return nil
}
