package devices

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/vladimirvivien/ktop/ui"
	"github.com/vladimirvivien/ktop/views/model"
)

type summaryPanel struct {
	title   string
	root    *tview.Flex
	text    *tview.TextView
	summary model.DevicesSummary
}

func newSummaryPanel(title string) *summaryPanel {
	tv := tview.NewTextView()
	tv.SetDynamicColors(true)
	tv.SetWrap(false)
	tv.SetBorder(false)

	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tv, 0, 1, false)
	root.SetBorder(true)
	root.SetTitle(title)
	root.SetTitleAlign(tview.AlignLeft)
	ui.SetFlexFocused(root, false)

	p := &summaryPanel{
		title: title,
		root:  root,
		text:  tv,
	}
	p.render()
	return p
}

func (p *summaryPanel) Layout(_ any)                 {}
func (p *summaryPanel) DrawHeader(_ any)             { p.render() }
func (p *summaryPanel) DrawFooter(_ any)             {}
func (p *summaryPanel) Clear()                       {}
func (p *summaryPanel) GetTitle() string             { return p.title }
func (p *summaryPanel) GetRootView() tview.Primitive { return p.root }
func (p *summaryPanel) GetChildrenViews() []tview.Primitive {
	return []tview.Primitive{p.root}
}

func (p *summaryPanel) SetFocused(focused bool) {
	ui.SetFlexFocused(p.root, focused)
}

func (p *summaryPanel) DrawBody(data any) {
	s, ok := data.(model.DevicesSummary)
	if !ok {
		return
	}
	p.summary = s
	p.render()
}

func (p *summaryPanel) render() {
	if p.text == nil {
		return
	}
	pal := ui.ActivePalette()
	mono := ui.IsMonochrome()
	if mono {
		p.text.SetBackgroundColor(tcell.ColorDefault)
		p.text.SetTextColor(tcell.ColorDefault)
	} else {
		p.text.SetBackgroundColor(pal.CanvasBg)
		p.text.SetTextColor(pal.DataSecondary)
	}

	lblOpen, valOpen, mutedOpen, okOpen, warnOpen, resetTag := "", "", "", "", "", ""
	if !mono {
		lblOpen = "[" + ui.TagFg(pal.DataPrimary) + "]"
		valOpen = "[" + ui.TagFg(pal.DataSecondary) + "]"
		mutedOpen = "[" + ui.TagFg(pal.StatusMuted) + "]"
		okOpen = "[" + ui.TagFg(pal.StatusOK) + "]"
		warnOpen = "[" + ui.TagFg(pal.StatusWarning) + "]"
		resetTag = "[-]"
	}

	s := p.summary
	sep := fmt.Sprintf("  %s|%s  ", mutedOpen, resetTag)

	accelTone := mutedOpen
	if s.AcceleratorsTotal > 0 {
		accelTone = okOpen
	}
	accelText := fmt.Sprintf("%sAccelerators:%s %s%d/%d alloc%s", lblOpen, resetTag, accelTone, s.AcceleratorsAllocated, s.AcceleratorsTotal, resetTag)
	if s.ExtendedTotal > 0 || s.DRADevicesTotal > 0 {
		accelText += fmt.Sprintf(" %s(Ext %d/%d, DRA %d/%d)%s",
			mutedOpen, s.ExtendedAllocated, s.ExtendedTotal, s.DRADevicesAllocated, s.DRADevicesTotal, resetTag)
	}

	draText := fmt.Sprintf("%sDRA:%s %sUnavailable%s", lblOpen, resetTag, mutedOpen, resetTag)
	if s.DRAAvailable {
		draText = fmt.Sprintf("%sDRA:%s %sActive (%d slices)%s", lblOpen, resetTag, okOpen, s.DRASlices, resetTag)
	}

	claimsTone := valOpen
	if s.ClaimsBound > 0 {
		claimsTone = okOpen
	}
	claimsText := fmt.Sprintf("%sClaims:%s %s%d/%d bound%s", lblOpen, resetTag, claimsTone, s.ClaimsBound, s.ClaimsTotal, resetTag)
	if s.ClaimsPending > 0 {
		claimsText += fmt.Sprintf(" %s(%d pending)%s", warnOpen, s.ClaimsPending, resetTag)
	}

	parts := []string{
		accelText,
		draText,
		claimsText,
		fmt.Sprintf("%sPods:%s %s%d%s", lblOpen, resetTag, valOpen, s.AcceleratorPods, resetTag),
	}
	if s.TaintedDevices > 0 {
		parts = append(parts, fmt.Sprintf("%sTainted:%s %s%d%s", lblOpen, resetTag, warnOpen, s.TaintedDevices, resetTag))
	}
	if s.DRAAvailable || s.DeviceClasses > 0 {
		parts = append(parts, fmt.Sprintf("%sClasses:%s %s%d%s", lblOpen, resetTag, valOpen, s.DeviceClasses, resetTag))
	}

	p.text.SetText(" " + strings.Join(parts, sep))
}
