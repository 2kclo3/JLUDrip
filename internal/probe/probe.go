package probe

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/2kclo3/JLUDrip/internal/config"
	securelog "github.com/2kclo3/JLUDrip/internal/logging"
	"github.com/2kclo3/JLUDrip/internal/protocol/drcomd"
	"github.com/2kclo3/JLUDrip/internal/retry"
	"github.com/2kclo3/JLUDrip/internal/transport"
)

var ErrRequestLimit = errors.New("probe request limit reached")

type Input struct {
	Config     config.Config
	Profile    drcomd.Profile
	Options    Options
	Transport  transport.Transport
	ResolvedIP net.IP
	BindIP     net.IP
	MAC        net.HardwareAddr
	Random     io.Reader
	Now        func() time.Time
}

type runner struct {
	input  Input
	result Result
	count  int
	remote net.Addr
}

type material struct {
	salt             drcomd.Salt
	clientIP         drcomd.IPv4
	md5a             drcomd.Digest
	tail1            drcomd.Tail1
	tail2            drcomd.Tail2
	keepAliveVersion drcomd.Version
	sequence         byte
}

func ProfileFromConfig(cfg config.ProfileConfig) (drcomd.Profile, error) {
	challenge, err := cfg.ChallengeVersionByte()
	if err != nil {
		return drcomd.Profile{}, err
	}
	auth, err := cfg.AuthVersionBytes()
	if err != nil {
		return drcomd.Profile{}, err
	}
	adapter, err := cfg.AdapterNumByte()
	if err != nil {
		return drcomd.Profile{}, err
	}
	keepAlive, err := cfg.InitialKeepAliveVersionBytes()
	if err != nil {
		return drcomd.Profile{}, err
	}
	control, err := cfg.ControlCheckByte()
	if err != nil {
		return drcomd.Profile{}, err
	}
	ipDog, err := cfg.IPDogByte()
	if err != nil {
		return drcomd.Profile{}, err
	}
	if challenge == 0x6a && auth == (drcomd.Version{0x6a, 0x00}) && adapter == 0x05 &&
		control == 0x20 && ipDog == 0x01 && keepAlive == (drcomd.Version{0xdc, 0x02}) &&
		cfg.BindLocalPort && cfg.LocalPort == config.DefaultPort {
		return drcomd.NewCurrentEnvironmentValidatedProfile(cfg.Name, challenge, auth, adapter, control, ipDog, keepAlive, cfg.BindLocalPort)
	}
	return drcomd.NewUnverifiedProfile(cfg.Name, challenge, auth, adapter, control, ipDog, keepAlive, cfg.BindLocalPort)
}

func Run(ctx context.Context, input Input) (Result, error) {
	if input.Now == nil {
		input.Now = time.Now
	}
	if input.Random == nil {
		input.Random = rand.Reader
	}
	result := newResult(input)
	if input.Transport == nil {
		return finishFailure(result, input.Now(), retry.ClassInternal, "probe transport is unavailable", false), &SafetyError{Reason: "transport is required"}
	}
	if err := ValidateSafety(input.Config, input.Options, input.ResolvedIP); err != nil {
		return finishFailure(result, input.Now(), retry.ClassInternal, "probe safety validation failed", false), err
	}
	if input.BindIP.To4() == nil {
		return finishFailure(result, input.Now(), retry.ClassInternal, "probe network identity is invalid", false), &SafetyError{Reason: "bind IPv4 is required"}
	}
	if len(input.MAC) != 6 {
		return finishFailure(result, input.Now(), retry.ClassInternal, "probe network identity is invalid", false), &SafetyError{Reason: "a 6-byte MAC address is required"}
	}
	r := &runner{input: input, result: result, remote: input.Transport.RemoteAddr()}
	probeCtx, cancel := context.WithTimeout(ctx, input.Options.TotalTimeout)
	defer cancel()
	defer input.Transport.Close()

	var session material
	challenge, err := r.initialChallenge(probeCtx)
	if err != nil {
		return r.failed(probeCtx, err)
	}
	session.salt, session.clientIP = challenge.Salt, challenge.ClientIP
	if input.Options.Stage == StageChallenge {
		return r.succeeded(), nil
	}

	if err := r.login(probeCtx, &session); err != nil {
		return r.failed(probeCtx, err)
	}
	if input.Options.Stage == StageLogin {
		return r.finishAuthenticated(probeCtx, &session)
	}
	if input.Options.Stage == StageLogout {
		if err := r.logout(probeCtx, &session); err != nil {
			return r.failed(probeCtx, err)
		}
		return r.succeeded(), nil
	}

	for round := 0; round < input.Options.HeartbeatRounds; round++ {
		if err := r.heartbeat(probeCtx, &session, round == 0); err != nil {
			if !input.Options.NoLogout {
				_ = r.logout(probeCtx, &session)
			}
			return r.failed(probeCtx, err)
		}
	}
	return r.finishAuthenticated(probeCtx, &session)
}

func (r *runner) initialChallenge(ctx context.Context) (drcomd.ChallengeResponse, error) {
	maxAttempts := 1 + r.input.Options.MaxRequests - minimumRequests(r.input.Options)
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		response, err := r.challenge(ctx, &r.result.Challenge, 0x02)
		if err == nil {
			return response, nil
		}
		lastErr = err
		if retry.Classify(err) != retry.ClassTransient || attempt+1 >= maxAttempts {
			break
		}
		delay := r.input.Config.Reconnect.InitialDelay.Duration()
		if delay < 100*time.Millisecond {
			delay = 100 * time.Millisecond
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return drcomd.ChallengeResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
	return drcomd.ChallengeResponse{}, lastErr
}

func newResult(input Input) Result {
	configured := input.Config.Server
	if ip := net.ParseIP(configured); ip != nil {
		configured = securelog.RedactIP(configured)
	}
	return Result{
		StartedAt:              input.Now(),
		StageRequested:         string(input.Options.Stage),
		ServerConfigured:       configured,
		ServerResolvedRedacted: securelog.RedactIP(input.ResolvedIP.String()),
		Port:                   input.Config.Port,
		Interface:              input.Config.Interface,
		BindIPRedacted:         securelog.RedactIP(input.BindIP.String()),
		MACRedacted:            securelog.RedactMAC(input.MAC.String()),
		ProfileName:            input.Profile.Name,
		ProfileStatus:          ProfileStatus(input.Profile),
		FinalState:             "probe_running",
	}
}

func ProfileStatus(profile drcomd.Profile) string {
	if profile.Verified {
		return "validated_on_current_environment"
	}
	return "unverified"
}

func (r *runner) challenge(ctx context.Context, attempt *AttemptResult, sequence byte) (drcomd.ChallengeResponse, error) {
	randomBytes, err := r.randomPair()
	if err != nil {
		return drcomd.ChallengeResponse{}, err
	}
	packet := drcomd.BuildChallengeRequest(r.input.Profile, sequence, randomBytes)
	responsePacket, err := r.exchange(ctx, packet, attempt)
	if err != nil {
		return drcomd.ChallengeResponse{}, err
	}
	response, err := drcomd.ParseChallengeResponse(responsePacket)
	if err != nil {
		r.failAttempt(attempt, err)
		return drcomd.ChallengeResponse{}, err
	}
	attempt.Success = true
	r.observe("challenge_packet_type_0x02")
	r.observe(fmt.Sprintf("challenge_response_len_%d", len(responsePacket)))
	r.observe("server_observed_client_ip_present")
	return response, nil
}

func (r *runner) login(ctx context.Context, session *material) error {
	randomBytes, err := r.randomPair()
	if err != nil {
		return err
	}
	packet, md5a, err := drcomd.BuildLoginRequest(r.input.Profile, drcomd.LoginRequest{
		Username: r.input.Config.Username,
		Password: r.input.Config.Password,
		Salt:     session.salt,
		MAC:      drcomd.MAC(r.input.MAC),
		ClientIP: session.clientIP,
		Hostname: r.input.Config.Hostname,
		OSInfo:   r.input.Config.OSInfo,
		Random:   randomBytes,
	})
	if err != nil {
		return err
	}
	responsePacket, err := r.exchange(ctx, packet, &r.result.Login)
	if err != nil {
		return err
	}
	response, err := drcomd.ParseLoginResponse(responsePacket)
	if err != nil {
		r.failAttempt(&r.result.Login, err)
		return err
	}
	r.result.Login.Success = true
	r.observe("login_packet_type_0x04")
	session.md5a, session.tail1 = md5a, response.Tail
	session.keepAliveVersion = r.input.Profile.InitialKeepAliveVer
	return nil
}

func (r *runner) heartbeat(ctx context.Context, session *material, sendExtra bool) error {
	randomBytes, err := r.randomPair()
	if err != nil {
		return err
	}
	packet := drcomd.BuildKeep38Request(session.md5a, session.tail1, randomBytes)
	responsePacket, err := r.exchange(ctx, packet, &r.result.Keep38)
	if err != nil {
		return err
	}
	keep38, err := drcomd.ParseKeep38Response(responsePacket)
	if err != nil {
		r.failAttempt(&r.result.Keep38, err)
		return err
	}
	r.result.Keep38.Success = true
	session.keepAliveVersion = keep38.KeepAliveVersion
	r.observe("keep38_response_len_ge_30")

	if sendExtra {
		if err := r.keep40Extra(ctx, session); err != nil {
			if retry.Classify(err) != retry.ClassTransient {
				return err
			}
			r.observe("keep40_extra_response_not_received")
		}
	}

	randomBytes, err = r.randomPair()
	if err != nil {
		return err
	}
	type1Packet := drcomd.BuildKeep40Type1Request(session.sequence, session.keepAliveVersion, randomBytes, session.tail2)
	session.sequence++
	responsePacket, err = r.exchange(ctx, type1Packet, &r.result.Keep40Type1)
	if err != nil {
		return err
	}
	type1, err := drcomd.ParseKeep40Type1Response(responsePacket)
	if err != nil {
		r.failAttempt(&r.result.Keep40Type1, err)
		return err
	}
	r.result.Keep40Type1.Success = true
	r.result.Keep40Type1.KeepAliveType = "0x02"
	session.tail2 = type1.Tail
	r.observe("keep40_type1_session_token_present")

	randomBytes, err = r.randomPair()
	if err != nil {
		return err
	}
	type3Packet := drcomd.BuildKeep40Type3Request(session.sequence, session.keepAliveVersion, randomBytes, session.tail2, session.clientIP)
	session.sequence++
	responsePacket, err = r.exchange(ctx, type3Packet, &r.result.Keep40Type3)
	if err != nil {
		return err
	}
	if _, err := drcomd.ParseKeep40Type3Response(responsePacket); err != nil {
		r.failAttempt(&r.result.Keep40Type3, err)
		return err
	}
	r.result.Keep40Type3.Success = true
	r.result.Keep40Type3.KeepAliveType = "0x04"
	r.observe("keep40_type3_inner_keepalive_type_0x04")
	return nil
}

func (r *runner) keep40Extra(ctx context.Context, session *material) error {
	randomBytes, err := r.randomPair()
	if err != nil {
		return err
	}
	packet := drcomd.BuildKeep40ExtraRequest(session.sequence, randomBytes)
	session.sequence++
	response, err := r.exchange(ctx, packet, &r.result.Keep40Extra)
	if err != nil {
		return err
	}
	if len(response) == 0 || response[0] != 0x07 {
		err := &drcomd.ProtocolError{Operation: "keep40 extra", Kind: drcomd.ErrorUnexpectedType}
		r.failAttempt(&r.result.Keep40Extra, err)
		return err
	}
	r.result.Keep40Extra.Success = true
	if len(response) >= 6 {
		r.result.Keep40Extra.KeepAliveType = fmt.Sprintf("0x%02x", response[5])
	}
	r.observe("keep40_extra_outer_packet_type_0x07")
	return nil
}

func (r *runner) logout(ctx context.Context, session *material) error {
	challengeAttempt := AttemptResult{}
	challenge, err := r.challenge(ctx, &challengeAttempt, 0x03)
	if err != nil {
		return err
	}
	r.observe("logout_challenge_success")
	packet, err := drcomd.BuildLogoutRequest(r.input.Profile, drcomd.LogoutRequest{
		Username: r.input.Config.Username,
		Password: r.input.Config.Password,
		Salt:     challenge.Salt,
		MAC:      drcomd.MAC(r.input.MAC),
		Tail:     session.tail1,
	})
	if err != nil {
		return err
	}
	response, err := r.exchange(ctx, packet, &r.result.Logout)
	if err != nil {
		return err
	}
	if err := drcomd.ParseLogoutResponse(response); err != nil {
		r.failAttempt(&r.result.Logout, err)
		return err
	}
	r.result.Logout.Success = true
	r.observe("logout_packet_type_0x04")
	return nil
}

func (r *runner) finishAuthenticated(ctx context.Context, session *material) (Result, error) {
	if !r.input.Options.NoLogout {
		if err := r.logout(ctx, session); err != nil {
			r.observe("best_effort_logout_incomplete")
		}
	}
	return r.succeeded(), nil
}

func (r *runner) exchange(ctx context.Context, packet []byte, attempt *AttemptResult) ([]byte, error) {
	*attempt = AttemptResult{Attempted: true}
	started := r.input.Now()
	defer func() { attempt.DurationMS = r.input.Now().Sub(started).Milliseconds() }()
	if r.count >= r.input.Options.MaxRequests {
		r.failAttempt(attempt, ErrRequestLimit)
		return nil, ErrRequestLimit
	}
	r.count++
	r.result.RequestCount = r.count
	requestCtx, cancel := context.WithTimeout(ctx, r.input.Options.IOTimeout)
	defer cancel()
	if err := r.input.Transport.Send(requestCtx, packet); err != nil {
		r.failAttempt(attempt, err)
		return nil, err
	}
	for {
		response, source, err := r.input.Transport.Receive(requestCtx)
		if err != nil {
			r.failAttempt(attempt, err)
			return nil, err
		}
		if !sameEndpoint(source, r.remote) {
			continue
		}
		attempt.ResponseLen = len(response)
		if len(response) > 0 {
			attempt.PacketType = fmt.Sprintf("0x%02x", response[0])
		}
		return response, nil
	}
}

func (r *runner) failAttempt(attempt *AttemptResult, err error) {
	class, message := safeError(err)
	attempt.Success = false
	attempt.ErrorClass = string(class)
	attempt.ErrorMessage = message
}

func (r *runner) failed(ctx context.Context, err error) (Result, error) {
	class, message := safeError(err)
	r.result.RequestCount = r.count
	r.result.FinishedAt = r.input.Now()
	r.result.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || transport.IsTimeout(err)
	r.result.FinalState = "probe_failed"
	r.result.FinalErrorClass = string(class)
	r.result.FinalErrorMessage = message
	return r.result, &Error{Class: class, Message: message}
}

func (r *runner) succeeded() Result {
	r.result.RequestCount = r.count
	r.result.FinishedAt = r.input.Now()
	r.result.FinalState = "probe_success"
	return r.result
}

func finishFailure(result Result, finished time.Time, class retry.Class, message string, timedOut bool) Result {
	result.FinishedAt = finished
	result.FinalState = "probe_failed"
	result.FinalErrorClass = string(class)
	result.FinalErrorMessage = message
	result.TimedOut = timedOut
	return result
}

type Error struct {
	Class   retry.Class
	Message string
}

func (e *Error) Error() string {
	return e.Message
}

func safeError(err error) (retry.Class, string) {
	if errors.Is(err, ErrRequestLimit) {
		return retry.ClassPolicy, "probe request limit reached"
	}
	class := retry.Classify(err)
	switch class {
	case retry.ClassCanceled:
		return class, "probe canceled"
	case retry.ClassAuthReject:
		return class, "authentication failed; check the configured JLU username and password"
	case retry.ClassCredential:
		return class, "credentials were rejected"
	case retry.ClassPolicy:
		return class, "authentication policy rejected the request"
	case retry.ClassTransient:
		return class, "network operation did not complete"
	case retry.ClassProtocol:
		return class, "protocol response was invalid"
	default:
		return retry.ClassInternal, "probe could not continue"
	}
}

func (r *runner) randomPair() ([2]byte, error) {
	var result [2]byte
	if _, err := io.ReadFull(r.input.Random, result[:]); err != nil {
		return [2]byte{}, fmt.Errorf("generate protocol random bytes")
	}
	return result, nil
}

func (r *runner) observe(code string) {
	r.result.Observations = append(r.result.Observations, Observation{Code: code})
}

func sameEndpoint(left, right net.Addr) bool {
	leftUDP, leftOK := left.(*net.UDPAddr)
	rightUDP, rightOK := right.(*net.UDPAddr)
	return leftOK && rightOK && leftUDP.Port == rightUDP.Port && leftUDP.IP.Equal(rightUDP.IP)
}
