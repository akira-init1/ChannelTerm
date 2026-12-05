package config

import "testing"

func TestProfileOriginTracksOnlyConnectionSettings(t *testing.T) {
	p := SerialConnection{ProfileHeader: ProfileHeader{ID: "CP-serial-0123456789abcdef0123456789abcdef"}, Port: "COM7"}
	p.SerialSettings, _ = ResolveSerialSettings(SerialSettings{}, p.SerialSettings, SerialSettings{})
	origin := p.Origin()
	p.Name = "Renamed"
	p.ChannelID = "unverified hint"
	p.Display.StatusBar = new(false)
	if origin != p.Origin() || !origin.Valid("serial") || origin.Valid("ssh") || origin.ID() != p.ID {
		t.Fatal("incorrect profile observation")
	}
	p.BaudRate = new(9600)
	if origin == p.Origin() {
		t.Fatal("wire settings change did not change observation")
	}
	for _, bad := range []ProfileOrigin{"invalid", ProfileOrigin(p.ID + "@bad"), origin + "a"} {
		if bad.Valid("serial") {
			t.Errorf("accepted malformed origin %s", bad)
		}
	}
	if !(ProfileOrigin("")).Valid("serial") {
		t.Fatal("anonymous connection must be supported")
	}
}
