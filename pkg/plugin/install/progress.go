package install

import (
	"io"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/ui/batch"
)

type progressReporter func(batch.Event)

func (report progressReporter) phase(name string) {
	report(batch.Event{Phase: name})
}

// Embed under a distinct name so ImageIndex(hash) remains callable.
type sourceIndex = v1.ImageIndex

// Observe only the selected bundle as SaveSelection streams it into the staging
// layout. Plugin manifests have exactly one layer, so snapshots are per job.
type progressIndex struct {
	sourceIndex
	report progressReporter
}

func (i progressIndex) Image(hash v1.Hash) (v1.Image, error) {
	defer perf.Track(nil, "install.progressIndex.Image")()
	img, err := i.sourceIndex.Image(hash)
	if err != nil {
		return nil, err
	}
	return progressImage{img, i.report}, nil
}

type progressImage struct {
	v1.Image
	report progressReporter
}

func (i progressImage) Layers() ([]v1.Layer, error) {
	defer perf.Track(nil, "install.progressImage.Layers")()
	layers, err := i.Image.Layers()
	if err != nil {
		return nil, err
	}
	manifest, err := i.Manifest()
	if err != nil {
		return nil, err
	}
	if len(layers) != 1 || len(manifest.Layers) != 1 {
		return nil, errUtils.ErrOCIIntegrity
	}
	return []v1.Layer{progressLayer{layers[0], manifest.Layers[0].Size, i.report}}, nil
}

type progressLayer struct {
	v1.Layer
	total  int64
	report progressReporter
}

func (l progressLayer) Compressed() (io.ReadCloser, error) {
	defer perf.Track(nil, "install.progressLayer.Compressed")()
	l.report(batch.Event{Phase: "Downloading", Total: l.total})
	reader, err := l.Layer.Compressed()
	if err != nil {
		return nil, err
	}
	return &progressReader{ReadCloser: reader, total: l.total, report: l.report}, nil
}

type progressReader struct {
	io.ReadCloser
	downloaded, total int64
	report            progressReporter
}

func (r *progressReader) Read(p []byte) (int, error) {
	defer perf.Track(nil, "install.progressReader.Read")()
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.downloaded += int64(n)
		r.report(batch.Event{Bytes: true, Downloaded: r.downloaded, Total: r.total})
	}
	return n, err
}

func (report progressReporter) withVersion(version string) progressReporter {
	return func(event batch.Event) {
		if event.Phase == "Downloading" {
			event.Version = version
		}
		report(event)
	}
}
