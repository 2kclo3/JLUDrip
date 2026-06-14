package drcomd

import "fmt"

type Profile struct {
	Name                string
	Verified            bool
	ChallengeVersion    byte
	AuthVersion         Version
	AdapterNum          byte
	ControlCheckStatus  byte
	IPDog               byte
	InitialKeepAliveVer Version
	BindLocalPort       bool
	OSVersionInfo       [20]byte
	DrCOMHeader         [9]byte
	ClientIdentifier    [40]byte
}

func NewUnverifiedProfile(
	name string,
	challengeVersion byte,
	authVersion Version,
	adapterNum byte,
	controlCheckStatus byte,
	ipDog byte,
	keepAliveVersion Version,
	bindLocalPort bool,
) (Profile, error) {
	if name == "" {
		return Profile{}, fmt.Errorf("unverified profile name must not be empty")
	}
	profile := Profile{
		Name:                name,
		Verified:            false,
		ChallengeVersion:    challengeVersion,
		AuthVersion:         authVersion,
		AdapterNum:          adapterNum,
		ControlCheckStatus:  controlCheckStatus,
		IPDog:               ipDog,
		InitialKeepAliveVer: keepAliveVersion,
		BindLocalPort:       bindLocalPort,
		OSVersionInfo: [20]byte{
			0x94, 0x00, 0x00, 0x00,
			0x06, 0x00, 0x00, 0x00,
			0x02, 0x00, 0x00, 0x00,
			0xf0, 0x23, 0x00, 0x00,
			0x02, 0x00, 0x00, 0x00,
		},
		DrCOMHeader: [9]byte{'D', 'r', 'C', 'O', 'M', 0x00, 0xcf, 0x07, challengeVersion},
	}
	copy(profile.ClientIdentifier[:], []byte("JLUDrip-unverified-profile"))
	return profile, nil
}

func NewCurrentEnvironmentValidatedProfile(
	name string,
	challengeVersion byte,
	authVersion Version,
	adapterNum byte,
	controlCheckStatus byte,
	ipDog byte,
	keepAliveVersion Version,
	bindLocalPort bool,
) (Profile, error) {
	profile, err := NewUnverifiedProfile(name, challengeVersion, authVersion, adapterNum, controlCheckStatus, ipDog, keepAliveVersion, bindLocalPort)
	if err != nil {
		return Profile{}, err
	}
	profile.Verified = true
	return profile, nil
}

func DefaultUnverifiedProfile() Profile {
	profile, err := NewUnverifiedProfile(
		"jlu-current-unverified",
		0x6a,
		Version{0x6a, 0x00},
		0x05,
		0x20,
		0x01,
		Version{0xdc, 0x02},
		true,
	)
	if err != nil {
		panic(err)
	}
	return profile
}
