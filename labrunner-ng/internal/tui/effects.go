package tui

import (
	"image"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fig"
	"bloomfx.dev/bloom/fig/fonts"
	"bloomfx.dev/bloom/fx"
	tea "charm.land/bubbletea/v2"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
)

const splashTime = 1300 * time.Millisecond

// effects is everything that moves without carrying information of its own.
// With motion turned off the screen has to stay complete.
type effects struct {
	// clock drives the endless effects. It only runs while one is visible, an
	// idle screen must not cost anything.
	clock  anim.Ticker
	splash anim.Presence
	logo   anim.Value
	shake  anim.Value
	burst  anim.Value
	seed   uint32
}

func newEffects() effects {
	return effects{
		clock:  anim.NewTicker(anim.FPS(30), anim.UnfocusedFPS(4)),
		splash: anim.NewPresence(anim.Duration(350 * time.Millisecond)),
		logo:   anim.NewValue(0, anim.Duration(900*time.Millisecond), anim.Ease(anim.OutCubic)),
		shake:  anim.NewValue(1, anim.Duration(450*time.Millisecond), anim.Ease(anim.Linear)),
		burst:  anim.NewValue(1, anim.Duration(1600*time.Millisecond), anim.Ease(anim.Linear)),
	}
}

func (e *effects) update(msg tea.Msg, endless bool) tea.Cmd {
	cmd := anim.Update(msg, &e.clock, &e.splash, &e.logo, &e.shake, &e.burst)
	switch {
	case endless:
		cmd = tea.Batch(cmd, e.clock.Start())
	case e.clock.Animating():
		e.clock.Stop()
	}
	return cmd
}

func (e *effects) phase(period time.Duration) float64 {
	return float64(e.clock.Elapsed()%period) / float64(period)
}

func (e *effects) celebrate() tea.Cmd {
	e.seed++
	return e.burst.Play(0, 1)
}

func (e *effects) fail() tea.Cmd { return e.shake.Play(0, 1) }

func (e *effects) intro() tea.Cmd {
	if !anim.Animates() {
		return nil
	}
	return tea.Batch(e.splash.ShowFor(splashTime), e.logo.To(1))
}

// endless reports whether something on screen moves until its state changes.
func (a *app) endless() bool {
	if a.fx.splash.Visible() || a.anyRunning() {
		return true
	}
	st := a.status[a.selected]
	switch {
	case a.selected == "":
		return false
	case st == nil || st.State == engine.StateUnhealthy:
		return true
	}
	// The overview stays open for hours, its map does not move.
	return a.inDetail && a.mapVisible() && a.live[a.selected].sessionsUp()
}

var splashID = bloom.NewID("splash")

func (a *app) logo() fig.TextNode {
	return fig.Text("Birdy Lab").Font(fonts.ANSICompact(), fonts.Small(), fonts.Mini()).Paint(fig.Gradient(a.th.brand...))
}

func (a *app) splashLayer() bloom.LayerNode {
	logo := a.logo().Each(a.fx.logo.Float(), fx.Decode{})
	center := image.Pt(a.w/2, a.h/2)
	var drops fx.Drops
	drops.Add(fx.Drop{At: center, Size: 1.6})
	screen := bloom.Transition(1, bloom.Centered(logo),
		fx.Ripple{Time: a.fx.clock.Elapsed(), Drops: drops, Color: a.th.accentColor, Glyphs: "·∙•"})
	return bloom.Layer(screen).ID(splashID).Size(a.w, a.h).Modal().Presence(a.fx.splash, fx.Fade{})
}

func (a *app) skipSplash() tea.Cmd {
	if a.fx.splash.Shown() {
		return a.fx.splash.Hide()
	}
	return nil
}
