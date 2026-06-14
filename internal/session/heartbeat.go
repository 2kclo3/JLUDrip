package session

import (
	"context"
	"errors"
	"time"

	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

func (c *Client) heartbeatLoop(ctx context.Context) error {
	failures := 0
	for {
		err := c.heartbeatRound(ctx)
		if err == nil {
			failures = 0
			if c.config.MaxHeartbeatRounds > 0 && c.material.heartbeatRounds >= c.config.MaxHeartbeatRounds {
				return nil
			}
		} else {
			if errors.Is(err, context.Canceled) {
				return err
			}
			failures++
			c.config.Logger.Info("heartbeat failed", "class", retry.Classify(err), "consecutive_failures", failures)
			if failures >= c.config.HeartbeatFailureThreshold {
				return err
			}
		}

		timer := time.NewTimer(c.config.HeartbeatInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *Client) heartbeatRound(ctx context.Context) error {
	randomBytes, err := c.randomPair()
	if err != nil {
		return err
	}
	responsePacket, err := c.exchangeExpected(ctx, drcomd.BuildKeep38Request(c.material.md5a, c.material.tail1, randomBytes), func(response []byte) bool {
		return len(response) > 0 && response[0] == 0x07 && (len(response) < 3 || response[2] != 0x28)
	})
	if err != nil {
		return err
	}
	keep38, err := drcomd.ParseKeep38Response(responsePacket)
	if err != nil {
		return err
	}
	c.material.keepAliveVersion = keep38.KeepAliveVersion

	if c.config.SendKeep40Extra && c.material.heartbeatRounds%10 == 0 {
		if err := c.keep40Extra(ctx); err != nil && !transport.IsTimeout(err) && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
	}

	randomBytes, err = c.randomPair()
	if err != nil {
		return err
	}
	type1Packet := drcomd.BuildKeep40Type1Request(
		c.material.sequence,
		c.material.keepAliveVersion,
		randomBytes,
		c.material.tail2,
	)
	c.material.sequence++
	responsePacket, err = c.exchangeExpected(ctx, type1Packet, func(response []byte) bool {
		return len(response) > 0 && response[0] == 0x07 && (len(response) < 6 || response[5] == 0x02)
	})
	if err != nil {
		return err
	}
	type1, err := drcomd.ParseKeep40Type1Response(responsePacket)
	if err != nil {
		return err
	}
	c.material.tail2 = type1.Tail

	randomBytes, err = c.randomPair()
	if err != nil {
		return err
	}
	type3Packet := drcomd.BuildKeep40Type3Request(
		c.material.sequence,
		c.material.keepAliveVersion,
		randomBytes,
		c.material.tail2,
		c.material.clientIP,
	)
	c.material.sequence++
	responsePacket, err = c.exchangeExpected(ctx, type3Packet, func(response []byte) bool {
		return len(response) > 0 && response[0] == 0x07 && (len(response) < 6 || response[5] == 0x04)
	})
	if err != nil {
		return err
	}
	if _, err := drcomd.ParseKeep40Type3Response(responsePacket); err != nil {
		return err
	}
	c.material.heartbeatRounds++
	return nil
}

func (c *Client) keep40Extra(ctx context.Context) error {
	randomBytes, err := c.randomPair()
	if err != nil {
		return err
	}
	packet := drcomd.BuildKeep40ExtraRequest(c.material.sequence, randomBytes)
	c.material.sequence++
	response, err := c.exchangeExpected(ctx, packet, func(response []byte) bool {
		return len(response) > 0 && response[0] == 0x07
	})
	if err != nil {
		return err
	}
	if len(response) < 1 {
		return &drcomd.ProtocolError{Operation: "keep40 extra", Kind: drcomd.ErrorShortPacket, Need: 1, Got: len(response)}
	}
	if response[0] != 0x07 {
		return &drcomd.ProtocolError{Operation: "keep40 extra", Kind: drcomd.ErrorUnexpectedType, Type: response[0]}
	}
	return nil
}
