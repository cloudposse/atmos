package batch

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/reflow/truncate"
)

// WithDownloadProgress shows a byte-weighted download separately from job completion.
func WithDownloadProgress() Option {
	return func(r *Renderer) {
		r.toolchainStyle = true
		r.downloads = make(map[int]transfer)
	}
}

type transfer struct{ downloaded, total int64 }

// Keep absolute snapshots across verification and completion. Jobs that finish
// without a transfer (e.g. cache hits) contribute no bytes to either sum.
func (r *Renderer) trackDownload(e *Event) {
	switch {
	case e.Bytes || e.Total > 0:
		r.downloads[e.ID] = transfer{e.Downloaded, e.Total}
	case e.Done:
		if _, ok := r.downloads[e.ID]; !ok {
			r.downloads[e.ID] = transfer{}
		}
	}
}

func (r *Renderer) downloadSummary() string {
	var downloaded, total int64
	known := len(r.downloads) == r.total
	for _, d := range r.downloads {
		downloaded += d.downloaded
		total += d.total
		if d.total <= 0 && d.downloaded > 0 {
			known = false
		}
	}
	counts := fmt.Sprintf("%d/%d complete, %d running", r.completed, r.total, len(r.active))
	if known && total > 0 && downloaded <= total {
		return fmt.Sprintf("Download %s %s", r.bar.ViewAs(float64(downloaded)/float64(total)), counts)
	}
	if downloaded > 0 {
		return fmt.Sprintf("%s downloaded, %s", fileSize(downloaded), counts)
	}
	return counts
}

// A single transfer owns one row. Drop the bar before sacrificing byte counts.
func (r *Renderer) singleDownload(e *Event, width int) string {
	label := r.activeLabel(e)
	switch e.Phase {
	case "Verifying publisher":
		label = "Verifying " + e.Label + " signature"
	case "Downloading":
		if e.Version != "" {
			label += " " + e.Version
		}
	}
	left := r.spinner.View() + " " + label
	if e.Phase != "Downloading" || (e.Total <= 0 && e.Downloaded == 0) {
		return truncate.StringWithTail(left, uint(width), "…")
	}
	return r.inlineTransfer(left, e, width)
}

func (r *Renderer) inlineTransfer(left string, e *Event, width int) string {
	const minColumns, maxBarWidth = 8, 18
	right := fileSize(e.Downloaded)
	if e.Total > 0 {
		right += "/" + fileSize(e.Total)
	}
	available := width - lipgloss.Width(right) - 2
	if available < minColumns {
		return truncate.StringWithTail(left, uint(width), "…")
	}
	left = truncate.StringWithTail(left, uint(available), "…")
	space := available - lipgloss.Width(left) - 2
	if e.Total > 0 && e.Downloaded <= e.Total && space >= minColumns {
		bar := r.bar
		bar.ShowPercentage = false
		bar.Width = min(maxBarWidth, space)
		left += "  " + bar.ViewAs(float64(e.Downloaded)/float64(e.Total))
	}
	return left + "  " + right
}
