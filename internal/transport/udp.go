package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

const defaultMaxDatagramSize = 2048

type UDP struct {
	conn       *net.UDPConn
	remote     *net.UDPAddr
	ioTimeout  time.Duration
	maxPacket  int
	operationM sync.Mutex
}

func NewUDP(local, remote *net.UDPAddr, ioTimeout time.Duration) (*UDP, error) {
	if remote == nil || remote.IP == nil || remote.IP.To4() == nil {
		return nil, fmt.Errorf("remote endpoint must be an IPv4 UDP address")
	}
	if ioTimeout <= 0 {
		return nil, fmt.Errorf("I/O timeout must be positive")
	}
	if local == nil {
		local = &net.UDPAddr{IP: net.IPv4zero, Port: 0}
	}
	conn, err := net.ListenUDP("udp4", local)
	if err != nil {
		return nil, wrapError("listen", err)
	}
	return &UDP{
		conn:      conn,
		remote:    cloneUDPAddr(remote),
		ioTimeout: ioTimeout,
		maxPacket: defaultMaxDatagramSize,
	}, nil
}

func (u *UDP) Send(ctx context.Context, packet []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	u.operationM.Lock()
	defer u.operationM.Unlock()
	return u.withDeadline(ctx, "send", func() error {
		written, err := u.conn.WriteToUDP(packet, u.remote)
		if err != nil {
			return err
		}
		if written != len(packet) {
			return fmt.Errorf("short UDP write")
		}
		return nil
	})
}

func (u *UDP) Receive(ctx context.Context) ([]byte, net.Addr, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	u.operationM.Lock()
	defer u.operationM.Unlock()
	buffer := make([]byte, u.maxPacket)
	var (
		read int
		from *net.UDPAddr
	)
	err := u.withDeadline(ctx, "receive", func() error {
		var err error
		read, from, err = u.conn.ReadFromUDP(buffer)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return append([]byte(nil), buffer[:read]...), cloneUDPAddr(from), nil
}

func (u *UDP) Close() error {
	return u.conn.Close()
}

func (u *UDP) LocalAddr() net.Addr {
	return u.conn.LocalAddr()
}

func (u *UDP) RemoteAddr() net.Addr {
	return cloneUDPAddr(u.remote)
}

func (u *UDP) withDeadline(ctx context.Context, operation string, fn func() error) error {
	deadline := time.Now().Add(u.ioTimeout)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	if err := u.conn.SetDeadline(deadline); err != nil {
		return wrapError(operation, err)
	}
	cancelDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = u.conn.SetDeadline(time.Now())
		close(cancelDone)
	})
	err := fn()
	if !stop() {
		<-cancelDone
	}
	_ = u.conn.SetDeadline(time.Time{})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return wrapError(operation, err)
}

func cloneUDPAddr(addr *net.UDPAddr) *net.UDPAddr {
	if addr == nil {
		return nil
	}
	return &net.UDPAddr{
		IP:   append(net.IP(nil), addr.IP...),
		Port: addr.Port,
		Zone: addr.Zone,
	}
}

func IsTimeout(err error) bool {
	var opErr *OpError
	return errors.As(err, &opErr) && opErr.Kind == ErrorTimeout
}
