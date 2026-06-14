package session

import (
	"context"
	"errors"
	"time"

	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

type heartbeatResult struct {
	Attempt           int
	SuccessfulRound   int
	Duration          time.Duration
	Keep38            string
	Keep40Extra       string
	Keep40ExtraLogged bool
	Keep40Type1       string
	Keep40Type3       string
}

func (c *Client) heartbeatLoop(ctx context.Context) error {
	failures := 0
	for {
		result, err := c.heartbeatRound(ctx)
		if err == nil {
			failures = 0
			c.logHeartbeatOK(result)
			if c.config.MaxHeartbeatRounds > 0 && c.material.heartbeatRounds >= c.config.MaxHeartbeatRounds {
				return nil
			}
		} else {
			if errors.Is(err, context.Canceled) {
				return err
			}
			failures++
			if failures >= c.config.HeartbeatFailureThreshold {
				c.logHeartbeatFailed(result, err, failures, "reauthenticate")
				c.logHeartbeatThreshold(failures)
				return err
			}
			c.logHeartbeatFailed(result, err, failures, "retry")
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

func (c *Client) heartbeatRound(ctx context.Context) (heartbeatResult, error) {
	c.material.heartbeatAttempts++
	result := heartbeatResult{
		Attempt:         c.material.heartbeatAttempts,
		SuccessfulRound: c.material.heartbeatRounds,
		Keep38:          "pending",
		Keep40Type1:     "pending",
		Keep40Type3:     "pending",
	}
	start := time.Now()
	randomBytes, err := c.randomPair()
	if err != nil {
		return result, err
	}
	responsePacket, err := c.exchangeExpected(ctx, drcomd.BuildKeep38Request(c.material.md5a, c.material.tail1, randomBytes), func(response []byte) bool {
		return len(response) > 0 && response[0] == 0x07 && (len(response) < 3 || response[2] != 0x28)
	})
	if err != nil {
		return result, err
	}
	keep38, err := drcomd.ParseKeep38Response(responsePacket)
	if err != nil {
		return result, err
	}
	result.Keep38 = "ok"
	c.material.keepAliveVersion = keep38.KeepAliveVersion

	if c.config.SendKeep40Extra && c.material.heartbeatRounds%10 == 0 {
		result.Keep40ExtraLogged = true
		c.material.keep40ExtraCount++
		if err := c.keep40Extra(ctx); err != nil {
			if !transport.IsTimeout(err) && !errors.Is(err, context.DeadlineExceeded) {
				return result, err
			}
			result.Keep40Extra = "timeout_ignored"
		} else {
			result.Keep40Extra = "ok"
		}
	}

	randomBytes, err = c.randomPair()
	if err != nil {
		return result, err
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
		return result, err
	}
	type1, err := drcomd.ParseKeep40Type1Response(responsePacket)
	if err != nil {
		return result, err
	}
	result.Keep40Type1 = "ok"
	c.material.tail2 = type1.Tail

	randomBytes, err = c.randomPair()
	if err != nil {
		return result, err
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
		return result, err
	}
	if _, err := drcomd.ParseKeep40Type3Response(responsePacket); err != nil {
		return result, err
	}
	result.Keep40Type3 = "ok"
	c.material.heartbeatRounds++
	result.SuccessfulRound = c.material.heartbeatRounds
	result.Duration = time.Since(start)
	return result, nil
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

func (c *Client) logHeartbeatOK(result heartbeatResult) {
	if !c.config.LogHeartbeats {
		return
	}
	if result.SuccessfulRound%c.config.HeartbeatLogEvery != 0 {
		return
	}
	args := []any{
		"round", result.SuccessfulRound,
		"successful", c.material.heartbeatRounds,
		"failed", c.material.heartbeatFailures,
		"keep40_extra_count", c.material.keep40ExtraCount,
		"last_duration_ms", result.Duration.Milliseconds(),
		"summary_interval", c.config.HeartbeatLogEvery,
	}
	c.config.Logger.Info("heartbeat summary", args...)
}

func (c *Client) logHeartbeatFailed(result heartbeatResult, err error, failures int, nextAction string) {
	c.material.heartbeatFailures++
	c.config.Logger.Info("heartbeat failed",
		"attempt", result.Attempt,
		"successful_round", result.SuccessfulRound,
		"error_class", heartbeatErrorClass(err),
		"consecutive_failures", failures,
		"next_action", nextAction,
	)
}

func (c *Client) logHeartbeatThreshold(failures int) {
	c.config.Logger.Info("heartbeat failure threshold reached; reauthenticating",
		"consecutive_failures", failures,
		"reason", "heartbeat_failure",
	)
	c.config.Logger.Info("reauthenticating", "reason", "heartbeat_failure")
}

func heartbeatErrorClass(err error) string {
	if transport.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return string(retry.Classify(err))
}
