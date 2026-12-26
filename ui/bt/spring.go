package bt

import (
	"math"

	"github.com/charmbracelet/harmonica"
)

const (
	springFPS        = 30
	springFreq       = 6.0
	springDamping    = 0.9
	springPosEpsilon = 0.002
	springVelEpsilon = 0.01
)

// SmoothGauge interpolates a scalar value toward a target using a near-critically
// damped harmonica spring that auto-settles to zero CPU cost when idle.
type SmoothGauge struct {
	spring harmonica.Spring
	value  float64
	vel    float64
	target float64
	inited bool
}

// NewSmoothGauge creates a SmoothGauge tuned for subtle non-bouncy meter transitions.
func NewSmoothGauge() SmoothGauge {
	return SmoothGauge{
		spring: harmonica.NewSpring(harmonica.FPS(springFPS), springFreq, springDamping),
	}
}

// SetTarget updates the desired target value. When animate is false or on the first
// sample, the gauge snaps immediately to avoid a distracting 0->N sweep at startup.
func (g *SmoothGauge) SetTarget(target float64, animate bool) {
	if g.spring == (harmonica.Spring{}) {
		g.spring = harmonica.NewSpring(harmonica.FPS(springFPS), springFreq, springDamping)
	}
	g.target = target
	if !g.inited || !animate {
		g.value = target
		g.vel = 0
		g.inited = true
	}
}

// Snap immediately moves the gauge to its current target.
func (g *SmoothGauge) Snap() {
	g.value = g.target
	g.vel = 0
	g.inited = true
}

// Step advances the spring by one 30fps frame. It returns true while still in motion.
func (g *SmoothGauge) Step() bool {
	if !g.inited {
		return false
	}
	if !g.Active() {
		g.value = g.target
		g.vel = 0
		return false
	}
	g.value, g.vel = g.spring.Update(g.value, g.vel, g.target)
	if !g.Active() {
		g.value = g.target
		g.vel = 0
		return false
	}
	return true
}

// Active reports whether the gauge is still animating toward its target.
// Tolerance scales proportionally for large magnitudes (e.g. byte rates) so
// gauges settle within ~0.6s across both [0..1] ratios and MB/s telemetry.
func (g *SmoothGauge) Active() bool {
	if !g.inited {
		return false
	}
	scale := math.Max(1.0, math.Max(math.Abs(g.target), math.Abs(g.value)))
	posEps := springPosEpsilon * scale
	velEps := springVelEpsilon * scale
	return math.Abs(g.value-g.target) > posEps || math.Abs(g.vel) > velEps
}

// Value returns the current rendered value.
func (g *SmoothGauge) Value() float64 {
	return g.value
}
