// Package podlogs streams Kubernetes container logs for Pods selected by a caller.
package podlogs

import (
	"context"
	"errors"
	"io"
	"sync"

	"golang.org/x/sync/errgroup"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	typedcore "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/cache"
	watchtools "k8s.io/client-go/tools/watch"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosio "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Copy reads one container with the exact log options supplied by its caller.
func Copy(ctx context.Context, pods typedcore.PodInterface, name string, opts *core.PodLogOptions, dst io.Writer) error {
	defer perf.Track(nil, "podlogs.Copy")()
	reader, err := pods.GetLogs(name, opts).Stream(ctx)
	if err != nil {
		return err
	}
	defer reader.Close()
	_, err = io.Copy(dst, reader)
	return err
}

// Selection limits the API list/watch and verifies ownership and containers on each Pod.
type Selection struct {
	LabelSelector string
	Containers    func(context.Context, *core.Pod) ([]string, error)
}

// Options applies the same tail and follow behavior to each selected container.
type Options struct {
	TailLines *int64
	Follow    bool
}

type streamKey struct {
	uid       types.UID
	container string
}
type containerStream struct {
	stop         context.CancelFunc
	restartCount int32
	containerID  string
}

type streams struct {
	pods      typedcore.PodInterface
	selection Selection
	tail      *int64
	follow    bool
	out       io.Writer
	writeMu   sync.Mutex
	seen      map[streamKey]containerStream
}

// Stream reads a namespaced snapshot, or follows existing and replacement Pods until canceled.
func Stream(ctx context.Context, pods typedcore.PodInterface, sel Selection, opts Options, out io.Writer) error {
	defer perf.Track(nil, "podlogs.Stream")()
	s := streams{pods: pods, selection: sel, tail: opts.TailLines, follow: opts.Follow, out: out, seen: map[streamKey]containerStream{}}
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error { return s.discover(ctx, group) })
	return group.Wait()
}

func (s *streams) discover(ctx context.Context, group *errgroup.Group) error {
	for {
		list, err := s.pods.List(ctx, metav1.ListOptions{LabelSelector: s.selection.LabelSelector})
		if err != nil {
			return err
		}
		if err := s.syncPods(ctx, group, list); err != nil {
			return err
		}
		if !s.follow {
			if len(s.seen) == 0 {
				return errUtils.ErrKubernetesNoLogTargets
			}
			return nil
		}
		err = s.watch(ctx, group, list.ResourceVersion)
		if !apierrors.IsResourceExpired(err) && !apierrors.IsGone(err) {
			return err
		}
	}
}

func (s *streams) syncPods(ctx context.Context, group *errgroup.Group, list *core.PodList) error {
	current := map[types.UID]bool{}
	for i := range list.Items {
		p := &list.Items[i]
		current[p.UID] = true
		if err := s.attach(ctx, group, p); err != nil {
			return err
		}
	}
	for key, stream := range s.seen {
		if !current[key.uid] {
			stream.stop()
			delete(s.seen, key)
		}
	}
	return nil
}

func (s *streams) watch(ctx context.Context, group *errgroup.Group, version string) error {
	w, err := watchtools.NewRetryWatcherWithContext(ctx, version, &cache.ListWatch{WatchFuncWithContext: func(ctx context.Context, o metav1.ListOptions) (watch.Interface, error) {
		o.LabelSelector = s.selection.LabelSelector
		stream, err := s.pods.Watch(ctx, o)
		var status *apierrors.StatusError
		if (apierrors.IsResourceExpired(err) || apierrors.IsGone(err)) && errors.As(err, &status) {
			// RetryWatcher recognizes expiration on the event stream. The API
			// can also report it when opening a watch with an expired version.
			events := make(chan watch.Event, 1)
			events <- watch.Event{Type: watch.Error, Object: &status.ErrStatus}
			close(events)
			return watch.NewProxyWatcher(events), nil
		}
		return stream, err
	}})
	if err != nil {
		return err
	}
	defer w.Stop()
	for event := range w.ResultChan() {
		if event.Type == watch.Error {
			return apierrors.FromObject(event.Object)
		}
		p, ok := event.Object.(*core.Pod)
		if !ok {
			continue
		}
		if event.Type == watch.Deleted {
			s.detach(p.UID)
			continue
		}
		if err := s.attach(ctx, group, p); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *streams) detach(uid types.UID) {
	for key, stream := range s.seen {
		if key.uid == uid {
			stream.stop()
			delete(s.seen, key)
		}
	}
}

func (s *streams) attach(ctx context.Context, group *errgroup.Group, p *core.Pod) error {
	containers, err := s.selection.Containers(ctx, p)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		s.detach(p.UID)
	}
	for _, name := range containers {
		key := streamKey{uid: p.UID, container: name}
		status := startedContainer(p, name)
		if status == nil {
			continue
		}
		if previous, ok := s.seen[key]; ok {
			if previous.restartCount == status.RestartCount && previous.containerID == status.ContainerID {
				continue
			}
			previous.stop()
		}
		streamCtx, stop := context.WithCancel(ctx)
		s.seen[key] = containerStream{stop: stop, restartCount: status.RestartCount, containerID: status.ContainerID}
		group.Go(func() error {
			defer stop()
			return s.copyContainer(streamCtx, p, name)
		})
	}
	return nil
}

func (s *streams) copyContainer(ctx context.Context, p *core.Pod, name string) error {
	dst := atmosio.NewLinePrefixWriter(p.Namespace+"/"+p.Name+"/"+name, s.out, &s.writeMu)
	err := Copy(ctx, s.pods, p.Name, &core.PodLogOptions{Container: name, TailLines: s.tail, Follow: s.follow}, dst)
	if s.follow && (apierrors.IsNotFound(err) || ctx.Err() != nil) {
		err = nil
	}
	return errors.Join(err, dst.Flush())
}

func startedContainer(p *core.Pod, name string) *core.ContainerStatus {
	for i := range p.Status.ContainerStatuses {
		status := &p.Status.ContainerStatuses[i]
		if status.Name == name && (status.State.Running != nil || status.State.Terminated != nil) {
			return status
		}
	}
	return nil
}
