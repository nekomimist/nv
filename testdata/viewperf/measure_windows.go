//go:build windows && cgo

// Package viewperf measures release binaries using a known color patch in
// the client area of its own child window. No screenshot is collected.
package viewperf

/*
#cgo LDFLAGS: -luser32 -lgdi32 -lpsapi -lwinmm
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <psapi.h>
#include <mmsystem.h>
#include <stdlib.h>

typedef struct {
    DWORD pid;
    HWND hwnd;
    int width;
    int height;
    int covered;
    int samples;
    int black;
    int failed;
    UINT dpi;
} child;

static int owns(child *p, HWND w) {
    DWORD pid = 0;
    return w && GetWindowThreadProcessId(w, &pid) && pid == p->pid;
}

static BOOL CALLBACK find_window(HWND w, LPARAM data) {
    child *p = (child *)data;
    if (owns(p, w) && IsWindowVisible(w) && !GetWindow(w, GW_OWNER)) {
        p->hwnd = w;
        return FALSE;
    }
    return TRUE;
}

static int matches(child *p, int r, int g, int b) {
    if (!p->hwnd)
        EnumWindows(find_window, (LPARAM)p);
    HWND w = p->hwnd;
    RECT bounds;
    if (!owns(p, w) || !GetClientRect(w, &bounds))
        return 0;
    p->width = bounds.right;
    p->height = bounds.bottom;
    POINT pt = {p->width/2, p->height/2};
    p->dpi = GetDpiForWindow(w);
    if (!ClientToScreen(w, &pt) || WindowFromPoint(pt) != w) {
        p->covered++;
        return 0;
    }
    // A flip-model swap chain can leave the window DC black. Only
    // sample the marker when this child owns the visible center point.
    HDC dc = GetDC(NULL);
    if (!dc)
        return 0;
    COLORREF rgb = GetPixel(dc, pt.x, pt.y);
    ReleaseDC(NULL, dc);
    p->samples++;
    p->black += rgb == RGB(0,0,0);
    p->failed += rgb == CLR_INVALID;
    return rgb != CLR_INVALID && abs(GetRValue(rgb)-r) < 10 &&
           abs(GetGValue(rgb)-g) < 10 && abs(GetBValue(rgb)-b) < 10;
}

static void key(child *p, UINT code, int down) {
    if (owns(p, p->hwnd)) {
        LPARAM scan = MapVirtualKeyW(code, MAPVK_VK_TO_VSC) << 16;
        PostMessageW(p->hwnd, down ? WM_KEYDOWN : WM_KEYUP, code,
                     1 | scan | (down ? 0 : 0xc0000000));
    }
}

static void close_window(child *p) {
    if (owns(p, p->hwnd))
        PostMessageW(p->hwnd, WM_CLOSE, 0, 0);
}

static int minimize(child *p) {
    return owns(p, p->hwnd) && PostMessageW(p->hwnd, WM_SYSCOMMAND, SC_MINIMIZE, 0);
}

static int minimized(child *p) {
    return owns(p, p->hwnd) && IsIconic(p->hwnd);
}

typedef struct {
    double cpu_ms;
    double working_mib;
    double peak_mib;
    double private_mib;
    double cycles;
} counters;

static int sample(child *p, counters *c) {
    HANDLE h = OpenProcess(PROCESS_QUERY_INFORMATION, FALSE, p->pid);
    if (!h)
        return 0;
    FILETIME creation, exit_time, kernel, user;
    PROCESS_MEMORY_COUNTERS_EX m = {0};
    ULONG64 cycles;
    int ok = QueryProcessCycleTime(h, &cycles) && GetProcessTimes(h, &creation, &exit_time, &kernel, &user)
             && GetProcessMemoryInfo(h, (PROCESS_MEMORY_COUNTERS *)&m, sizeof(m));
    CloseHandle(h);
    if (!ok)
        return 0;
    ULARGE_INTEGER k, u;
    k.LowPart = kernel.dwLowDateTime;
    k.HighPart = kernel.dwHighDateTime;
    u.LowPart = user.dwLowDateTime;
    u.HighPart = user.dwHighDateTime;
    c->cycles = (double)cycles;
    c->cpu_ms = (k.QuadPart+u.QuadPart)/1e4;
    c->working_mib = m.WorkingSetSize/1048576.;
    c->peak_mib = m.PeakWorkingSetSize/1048576.;
    c->private_mib = m.PrivateUsage/1048576.;
    return 1;
}
*/
import "C"

import (
	"image/color"
	"testing"
	"time"
)

type child struct{ info C.child }

func monitor(pid int) *child {
	return &child{info: C.child{pid: C.DWORD(pid)}}
}

func (c *child) close() { C.close_window(&c.info) }

func (c *child) minimize(t *testing.T) {
	t.Helper()
	if C.minimize(&c.info) == 0 {
		t.Fatal("cannot minimize the test window")
	}
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		if C.minimized(&c.info) != 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("test window did not minimize")
}

func (c *child) timing(t *testing.T, start time.Time, patch color.RGBA, key int) float64 {
	t.Helper()
	covered := c.info.covered
	if key != 0 {
		C.key(&c.info, C.UINT(key), 1)
		defer C.key(&c.info, C.UINT(key), 0)
	}
	for time.Since(start) < 6*time.Second {
		if C.matches(&c.info, C.int(patch.R), C.int(patch.G), C.int(patch.B)) != 0 {
			return float64(time.Since(start)) / float64(time.Millisecond)
		}
		if key != 0 && c.info.covered != covered {
			t.Fatal("child center obscured during page turn, discarding this trial")
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no matching center patch in child client %dx%d at DPI %d for key %d, covered %d sampled %d black %d failed %d", c.info.width, c.info.height, c.info.dpi, key, c.info.covered, c.info.samples, c.info.black, c.info.failed)
	return 0
}

func (c *child) sample(t *testing.T) C.counters {
	var values C.counters
	if C.sample(&c.info, &values) == 0 {
		t.Fatal("process counters unavailable")
	}
	return values
}

func prepare(t *testing.T) {
	C.SetProcessDPIAware()
	if C.timeBeginPeriod(1) == 0 {
		t.Cleanup(func() { C.timeEndPeriod(1) })
	}
}
