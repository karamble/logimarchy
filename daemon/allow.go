package daemon

import (
	"github.com/karamble/logimarchy/gamemode"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/lighting"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/perkey"
)

// Allow is every call the daemon may make to a device, on a cable or
// behind a receiver: reading, onboard control and writes, the button spy,
// lighting, brightness, per-key colours and the game lock's keys. Nothing
// outside it, such as a firmware update, is sent.
var Allow = hidpp.ReadOnly.With(onboard.Control).With(onboard.Write).With(onboard.Spy).
	With(lighting.Set).With(lighting.SetRGB).With(lighting.SetBrightness).
	With(perkey.Set).With(perkey.SetV2).With(gamemode.Set)
