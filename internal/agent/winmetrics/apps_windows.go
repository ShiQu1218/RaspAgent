//go:build windows

package winmetrics

import (
	"context"
	"log"
	"runtime"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"github.com/shirou/gopsutil/v4/process"
	"golang.org/x/sys/windows"
)

// appState accumulates process marks and the GPU query between collections.
type appState struct {
	mu        sync.Mutex
	marks     map[int32]cpuMark
	at        time.Time
	gpu       *pdhQuery
	gpuFailed bool
}

var state = appState{marks: map[int32]cpuMark{}}

func collectApps(ctx context.Context) ([]App, error) {
	state.mu.Lock()
	defer state.mu.Unlock()
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	samples := make([]procSample, 0, len(procs))
	marks := map[int32]cpuMark{}
	for _, p := range procs {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		sample, err := appSample(ctx, p)
		if err != nil {
			continue // access denied and friends: exclude the process
		}
		samples = append(samples, sample)
		marks[sample.PID] = cpuMark{CreateTime: sample.CreateTime, CPUSeconds: sample.CPUSeconds}
	}
	elapsed := now.Sub(state.at)
	if state.at.IsZero() {
		elapsed = 0
	}
	apps := topApps(samples, state.marks, elapsed, runtime.NumCPU(), state.gpuValues(ctx))
	state.marks, state.at = marks, now
	return apps, nil
}

func appSample(ctx context.Context, p *process.Process) (procSample, error) {
	name, err := p.NameWithContext(ctx)
	if err != nil {
		return procSample{}, err
	}
	createTime, err := p.CreateTimeWithContext(ctx)
	if err != nil {
		return procSample{}, err
	}
	times, err := p.TimesWithContext(ctx)
	if err != nil {
		return procSample{}, err
	}
	memory, err := p.MemoryInfoWithContext(ctx)
	if err != nil {
		return procSample{}, err
	}
	return procSample{PID: int32(p.Pid), CreateTime: createTime, Name: name, CPUSeconds: times.User + times.System, Memory: memory.RSS}, nil
}

const pdhCounterPath = `\GPU Engine(*)\Utilization Percentage`

const (
	pdhFmtDouble = 0x00000200
	pdhMoreData  = 0x800007D2
	pdhValidData = 0x00000000
	pdhNewData   = 0x00000001
)

var pdh = windows.NewLazySystemDLL("pdh.dll")

// gpuValues returns per-process GPU utilization, or nil when unavailable.
func (s *appState) gpuValues(ctx context.Context) map[int32]float64 {
	if err := ctx.Err(); err != nil {
		return nil
	}
	if s.gpuFailed {
		return nil
	}
	if s.gpu == nil {
		q, err := openPdhQuery(pdhCounterPath)
		if err != nil {
			log.Printf("GPU engine counters: %v", err)
			s.gpuFailed = true
			return nil
		}
		s.gpu = q
	}
	values, err := s.gpu.values()
	if err != nil {
		log.Printf("GPU engine counters: %v", err)
		return nil
	}
	if s.gpu.fresh {
		return nil // the first collection of a new query only initializes the counters
	}
	return gpuByPID(values)
}

// pdhQuery wraps one PDH query over the GPU Engine counter set.
type pdhQuery struct {
	query       windows.Handle
	counter     windows.Handle
	collections int
	fresh       bool
}

func openPdhQuery(path string) (*pdhQuery, error) {
	var query windows.Handle
	if status, _, _ := pdh.NewProc("PdhOpenQueryW").Call(0, 0, uintptr(unsafe.Pointer(&query))); status != 0 {
		return nil, pdhErr("open query", status)
	}
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var counter windows.Handle
	if status, _, _ := pdh.NewProc("PdhAddEnglishCounterW").Call(uintptr(query), uintptr(unsafe.Pointer(pathPtr)), 0, uintptr(unsafe.Pointer(&counter))); status != 0 {
		return nil, pdhErr("add counter", status)
	}
	return &pdhQuery{query: query, counter: counter}, nil
}

// values collects the query once and reads all counter instances.
func (q *pdhQuery) values() (map[string]float64, error) {
	q.collections++
	q.fresh = q.collections == 1
	if status, _, _ := pdh.NewProc("PdhCollectQueryData").Call(uintptr(q.query)); status != 0 {
		return nil, pdhErr("collect data", status)
	}
	if q.fresh {
		return nil, nil // rate counters need two collections before they hold data
	}
	items, err := readCounterArray(q.counter)
	if err != nil {
		return nil, err
	}
	values := make(map[string]float64, len(items))
	for _, item := range items {
		if item.CStatus != pdhValidData && item.CStatus != pdhNewData {
			continue
		}
		values[windows.UTF16PtrToString(item.Name)] = item.Double
	}
	return values, nil
}

func pdhErr(step string, status uintptr) error {
	return pdhStatusError{step, status}
}

type pdhStatusError struct {
	step   string
	status uintptr
}

func (e pdhStatusError) Error() string {
	return e.step + ": PDH status 0x" + strconv.FormatUint(uint64(e.status), 16)
}

// pdhCounterValueItem mirrors PDH_FMT_COUNTERVALUE_ITEM_W;
// the 8-byte union forces Double to offset 16, as in C.
type pdhCounterValueItem struct {
	Name    *uint16
	CStatus uint32
	Double  float64
}

// readCounterArray reads PDH_FMT_COUNTERVALUE_ITEM_W entries, calling twice when the
// buffer must grow (PDH_MORE_DATA).
func readCounterArray(counter windows.Handle) ([]pdhCounterValueItem, error) {
	array := pdh.NewProc("PdhGetFormattedCounterArrayW")
	// Signature: (hCounter, dwFormat, *lpdwBufferSize, *lpdwItemCount, ItemBuffer).
	var size, count uint32
	status, _, _ := array.Call(uintptr(counter), pdhFmtDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if status != pdhMoreData {
		return nil, pdhErr("size counters", status)
	}
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	status, _, _ = array.Call(uintptr(counter), pdhFmtDouble, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&buf[0])))
	if status != 0 {
		return nil, pdhErr("read counters", status)
	}
	items := unsafe.Slice((*pdhCounterValueItem)(unsafe.Pointer(&buf[0])), count)
	out := make([]pdhCounterValueItem, count)
	copy(out, items)
	return out, nil
}
