package uui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unsafe"

	"github.com/jupiterrider/purego-sdl3/sdl"
)

// FilePicker abstracts native file/directory selection. Methods launch an
// async native dialog and invoke onDone exactly once, on the App's main
// thread, with the single selected path or an error (user cancel, no desktop,
// SDL failure, or a cancelled context). onDone must never block and must only
// touch widget/texture state — it runs inside the event loop.
type FilePicker interface {
	BrowseDirectory(ctx context.Context, title string, onDone func(path string, err error))
	BrowseFile(ctx context.Context, title string, onDone func(path string, err error))
}

// ErrDialogCanceled is the error for a dialog the user dismissed without a
// selection (no native failure). Callers normally treat it as a no-op.
var ErrDialogCanceled = errors.New("file dialog canceled")

// nativeDialogError wraps an SDL-reported failure (e.g. no portal/backend on a
// headless system). Distinct from ErrDialogCanceled so callers can tell a
// cancel from a real failure.
type nativeDialogError struct{ cause string }

func (e *nativeDialogError) Error() string { return "native file dialog: " + e.cause }

// pickerRequest is one queued Browse call.
type pickerRequest struct {
	ctx    context.Context
	title  string
	folder bool
	onDone func(string, error)
}

// SDLFilePicker drives SDL3's native async file/folder dialogs. One
// process-scoped instance is created in main and owns exactly one long-lived
// DialogFileCallback, reused for every dialog. Requests are serialized FIFO so
// only one native dialog is ever open; the SDL callback runs on an SDL thread
// with nil userdata (no Go pointer crosses the C boundary — the active request
// is identified by serialization, not by userdata), copies the result, and
// posts a completion to App's main queue, where all widget/texture work runs.
type SDLFilePicker struct {
	app    *App
	cb     sdl.DialogFileCallback
	launch func(req *pickerRequest) // calls SDL with p.cb and nil userdata; injectable for tests

	mu      sync.Mutex
	queue   []*pickerRequest
	active  *pickerRequest
	stopped bool
}

// NewSDLFilePicker builds the process-scoped picker. The DialogFileCallback is
// allocated exactly once here and bound for the lifetime of the picker.
func NewSDLFilePicker(app *App) *SDLFilePicker {
	p := &SDLFilePicker{app: app}
	p.cb = sdl.NewDialogFileCallback(func(_ unsafe.Pointer, filelist []string, _ int32) {
		// Read SDL's per-thread error on the callback thread (before it is
		// cleared) so a native failure is distinguishable from a user cancel.
		sdlErr := strings.TrimSpace(sdl.GetError())
		p.onNative(filelist, sdlErr)
	})
	p.launch = func(req *pickerRequest) { p.sdlLaunch(req) }
	return p
}

func (p *SDLFilePicker) BrowseDirectory(ctx context.Context, title string, onDone func(string, error)) {
	p.enqueue(&pickerRequest{ctx: ctx, title: title, folder: true, onDone: onDone})
}

func (p *SDLFilePicker) BrowseFile(ctx context.Context, title string, onDone func(string, error)) {
	p.enqueue(&pickerRequest{ctx: ctx, title: title, folder: false, onDone: onDone})
}

func (p *SDLFilePicker) enqueue(req *pickerRequest) {
	if req.ctx == nil {
		req.ctx = context.Background()
	}
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		// Picker is shutting down: report it on the main thread, not here.
		p.app.PostCompletion(func() { req.onDone("", ErrDialogCanceled) })
		return
	}
	p.queue = append(p.queue, req)
	p.mu.Unlock()
	// Native dialogs must be opened on the SDL main thread even if a caller
	// enqueues from another goroutine.
	p.app.PostCompletion(p.pump)
}

// pump launches the next queued request when no dialog is active. It runs
// only on the App main thread: SDL requires native dialog creation there. At
// most one request is active at a time.
func (p *SDLFilePicker) pump() {
	p.mu.Lock()
	if p.active != nil || p.stopped || len(p.queue) == 0 {
		p.mu.Unlock()
		return
	}
	req := p.queue[0]
	p.queue = p.queue[1:]
	p.active = req
	p.mu.Unlock()

	// Logical cancellation: a request whose ctx died while queued never opens
	// a native dialog (SDL has no cancel API, so cancellation is resolved here
	// and in the callback).
	if err := req.ctx.Err(); err != nil {
		p.finish("", err)
		return
	}
	p.launch(req)
}

// onNative is the SDL callback target (runs on an SDL thread). userdata is nil
// by construction; the active request is identified by serialization.
func (p *SDLFilePicker) onNative(filelist []string, sdlErr string) {
	path, err := interpretResult(filelist, sdlErr)
	p.finish(path, err)
}

// finish copies a native result into an App main-thread completion. The
// completion clears active, applies logical cancellation, invokes onDone, and
// starts the next dialog. Keeping pump there is essential: SDL requires dialog
// creation on the main thread, while this function runs on an SDL callback
// thread.
func (p *SDLFilePicker) finish(path string, err error) {
	p.mu.Lock()
	req := p.active
	stopped := p.stopped
	p.mu.Unlock()
	if stopped || req == nil {
		return
	}
	// PostCompletion returns false once the App is stopping; the result is then
	// dropped so no widget work runs after SDL teardown begins.
	p.app.PostCompletion(func() {
		p.mu.Lock()
		if p.stopped || p.active != req {
			p.mu.Unlock()
			return
		}
		p.active = nil
		p.mu.Unlock()

		// Cancellation wins over the native outcome: a caller that gave up gets
		// ctx.Err() and any selection is discarded, even on a successful pick.
		if cerr := req.ctx.Err(); cerr != nil {
			path, err = "", cerr
		}
		req.onDone(path, err)
		p.pump()
	})
}

// Stop halts new launches. An in-flight native dialog still completes (SDL owns
// it) but its result is dropped once the App queue is stopped.
func (p *SDLFilePicker) Stop() {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
}

// interpretResult maps the SDL filelist (single selection) plus the per-thread
// SDL error to one path or a sentinel error. An empty list with no SDL error
// is a user cancel; an empty list with an SDL error is a native failure.
func interpretResult(filelist []string, sdlErr string) (string, error) {
	if len(filelist) > 0 {
		return filelist[0], nil
	}
	if sdlErr != "" {
		return "", &nativeDialogError{cause: sdlErr}
	}
	return "", ErrDialogCanceled
}

// sdlLaunch builds the SDL3 dialog properties (title, parent window, single
// selection, folder vs open-file type) and launches the async dialog with the
// picker's shared callback and nil userdata.
func (p *SDLFilePicker) sdlLaunch(req *pickerRequest) {
	props := sdl.CreateProperties()
	if props == 0 {
		// Can't even build the property set; route the failure through finish so
		// the queue still advances and the caller gets a native error.
		p.finish("", &nativeDialogError{cause: strings.TrimSpace(sdl.GetError())})
		return
	}
	defer sdl.DestroyProperties(props)
	sdl.SetStringProperty(props, sdl.PropFileDialogTitleString, req.title)
	sdl.SetBooleanProperty(props, sdl.PropFileDialogManyBoolean, false) // single selection
	// The window pointer is SDL's C handle carried as *sdl.Window; it is not a
	// Go object, so passing it as a pointer property is the documented way to
	// parent the dialog and does not pass a Go pointer into C.
	if p.app != nil && p.app.Window != nil {
		sdl.SetPointerProperty(props, sdl.PropFileDialogWindowPointer, unsafe.Pointer(p.app.Window))
	}
	kind := sdl.FileDialogOpenFile
	if req.folder {
		kind = sdl.FileDialogOpenFolder
	}
	sdl.ShowFileDialogWithProperties(kind, p.cb, nil, props)
}

// Compile-time assertion that SDLFilePicker satisfies FilePicker.
var _ FilePicker = (*SDLFilePicker)(nil)
