package sessiontest

type Scenario struct {
	DropInitialChallenges int
	LoginRejectCode       byte
	ShortLoginResponses   int
	FailHeartbeatsAfter   int
	HeartbeatFailures     int
	WrongSourceFirst      bool
	IgnoreKeep40Extra     bool
	DropLogoutResponse    bool
}

func NormalScenario() Scenario {
	return Scenario{}
}

func LoginRejected(code byte) Scenario {
	return Scenario{LoginRejectCode: code}
}

func ChallengeTimeouts(count int) Scenario {
	return Scenario{DropInitialChallenges: count}
}

func LoginShortPacket() Scenario {
	return Scenario{ShortLoginResponses: 1}
}

func HeartbeatFailures(afterSuccessful, failures int) Scenario {
	return Scenario{FailHeartbeatsAfter: afterSuccessful, HeartbeatFailures: failures}
}
