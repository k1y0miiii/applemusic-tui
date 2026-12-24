//go:build windows

package visualizer

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

// COM interfaces and capture buffers are owned by one OS thread for their
// entire lifetime. Closing the PCM source signals the pump and waits for its
// deferred COM releases to finish.
func openSystemSource() (Source, error) {
	type result struct {
		s   Source
		err error
	}
	ready := make(chan result, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		var source *pcmSource
		err := captureLoopback(func(format Format) (*pcmSource, error) {
			s, err := newPCMSource("WASAPI", format, 8, func() error { <-finished; return nil })
			if err == nil {
				source = s
				ready <- result{s, nil}
			}
			return s, err
		})
		if source == nil {
			ready <- result{nil, err}
		} else if err != nil {
			source.fail(err)
		}
	}()
	r := <-ready
	return r.s, r.err
}
func captureLoopback(start func(Format) (*pcmSource, error)) error {
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		if e, ok := err.(*ole.OleError); !ok || e.Code() != 1 {
			return err
		} // S_FALSE is successful.
	}
	defer ole.CoUninitialize()
	var enumerator *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &enumerator); err != nil {
		return err
	}
	defer enumerator.Release()
	var device *wca.IMMDevice
	if err := enumerator.GetDefaultAudioEndpoint(wca.ERender, wca.EMultimedia, &device); err != nil {
		return err
	}
	defer device.Release()
	// go-wca v0.3.0 passes a pointer instead of the CLSCTX value to Activate.
	var client *wca.IAudioClient
	hr, _, _ := syscall.SyscallN(device.VTable().Activate, uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(wca.IID_IAudioClient)), wca.CLSCTX_ALL, 0, uintptr(unsafe.Pointer(&client)))
	if hr != 0 {
		return ole.NewError(hr)
	}
	defer client.Release()
	var mix *wca.WAVEFORMATEX
	if err := client.GetMixFormat(&mix); err != nil {
		return err
	}
	defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(mix)))
	channels := int(mix.NChannels)
	// WAVEFORMATEXTENSIBLE has the SubFormat GUID at byte offset 24.
	floatMix := mix.WFormatTag == 3
	if mix.WFormatTag == 0xfffe && mix.CbSize >= 22 {
		sub := (*ole.GUID)(unsafe.Add(unsafe.Pointer(mix), 24))
		floatMix = *sub == *ole.NewGUID("{00000003-0000-0010-8000-00AA00389B71}")
	}
	if !floatMix || mix.WBitsPerSample != 32 || channels < 1 || int(mix.NBlockAlign) != 4*channels {
		return fmt.Errorf("unsupported WASAPI mix format %x/%d", mix.WFormatTag, mix.WBitsPerSample)
	}
	if err := client.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_LOOPBACK, 1000000, 0, mix, nil); err != nil {
		return err
	}
	var capture *wca.IAudioCaptureClient
	if err := client.GetService(wca.IID_IAudioCaptureClient, &capture); err != nil {
		return err
	}
	defer capture.Release()
	if err := client.Start(); err != nil {
		return err
	}
	defer client.Stop()
	source, err := start(Format{SampleRate: int(mix.NSamplesPerSec), Channels: min(2, channels)})
	if err != nil {
		return err
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-source.done:
			return nil
		case <-ticker.C:
		}
		for {
			var n, flags uint32
			if err := capture.GetNextPacketSize(&n); err != nil {
				return err
			}
			if n == 0 {
				break
			}
			var ptr *byte
			if err := capture.GetBuffer(&ptr, &n, &flags, nil, nil); err != nil {
				return err
			}
			var pcm []float32
			if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT != 0 || ptr == nil {
				pcm = make([]float32, int(n)*min(channels, 2))
			} else {
				pcm = unsafe.Slice((*float32)(unsafe.Pointer(ptr)), int(n)*channels)
				if channels > 2 {
					stereo := make([]float32, 2*int(n))
					for i := range int(n) {
						copy(stereo[i*2:i*2+2], pcm[i*channels:i*channels+2])
					}
					pcm = stereo
				}
			}
			source.write(pcm) // makes a copy before we release the WASAPI buffer
			if err := capture.ReleaseBuffer(n); err != nil {
				return err
			}
		}
	}
}
