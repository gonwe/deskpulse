package metrics

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type ProcEntry struct {
	Name string  `json:"name"`
	CPU  float64 `json:"cpu"`
}

type MemProcEntry struct {
	Name  string  `json:"name"`
	MemMB float64 `json:"mem_mb"`
}

type SensorTemp struct {
	Label string  `json:"label"`
	Temp  float64 `json:"temp"`
}

type SystemSnapshot struct {
	Host           string         `json:"host"`
	CPUPercent     float64        `json:"cpu"`
	CPUTemp        *float64       `json:"cpu_temp,omitempty"`
	CPUActiveCores int            `json:"cpu_active_cores"`
	CPUTotalCores  int            `json:"cpu_total_cores"`
	CPUPerCore     []int          `json:"cpu_per_core,omitempty"`
	CPUFreqMHz     int            `json:"cpu_freq_mhz,omitempty"`
	Load1          float64        `json:"load1"`
	Load5          float64        `json:"load5"`
	Load15         float64        `json:"load15"`
	Threads        int            `json:"threads"`
	GPUName        string         `json:"gpu_name,omitempty"`
	GPUUtil        *float64       `json:"gpu_util,omitempty"`
	GPUTemp        *float64       `json:"gpu_temp,omitempty"`
	GPUPower       *float64       `json:"gpu_power,omitempty"`
	GPUClockMHz    *int           `json:"gpu_clock_mhz,omitempty"`
	GPUMaxClockMHz *int           `json:"gpu_max_clock_mhz,omitempty"`
	GPUMemClockMHz *int           `json:"gpu_mem_clock_mhz,omitempty"`
	GPUFanPct      *int           `json:"gpu_fan_pct,omitempty"`
	GPUPState      string         `json:"gpu_pstate,omitempty"`
	GPUActiveCores *int           `json:"gpu_active_cores,omitempty"`
	GPUTotalCores  *int           `json:"gpu_total_cores,omitempty"`
	GPUMemUsedGB   *float64       `json:"gpu_mem_used_gb,omitempty"`
	GPUMemTotalGB  *float64       `json:"gpu_mem_total_gb,omitempty"`
	RAMUsedGB      float64        `json:"ram_used_gb"`
	RAMTotalGB     float64        `json:"ram_total_gb"`
	RAMCachedGB    float64        `json:"ram_cached_gb"`
	SwapUsedGB     float64        `json:"swap_used_gb"`
	SwapTotalGB    float64        `json:"swap_total_gb"`
	NetDownBps     float64        `json:"net_down_bps"`
	NetUpBps       float64        `json:"net_up_bps"`
	NetRxTotalGB   float64        `json:"net_rx_total_gb"`
	NetTxTotalGB   float64        `json:"net_tx_total_gb"`
	NetIface       string         `json:"net_iface"`
	LocalIP        string         `json:"local_ip,omitempty"`
	TCPConns       int            `json:"tcp_conns"`
	PingMs         *int           `json:"ping_ms,omitempty"`
	DiskPercent    int            `json:"disk"`
	DiskUsedGB     float64        `json:"disk_used_gb"`
	DiskTotalGB    float64        `json:"disk_total_gb"`
	DiskAvailGB    float64        `json:"disk_avail_gb"`
	DiskReadBps    float64        `json:"disk_read_bps"`
	DiskWriteBps   float64        `json:"disk_write_bps"`
	Sensors        []SensorTemp   `json:"sensors,omitempty"`
	UptimeSec      int64          `json:"up"`
	TopProcs       []ProcEntry    `json:"top,omitempty"`
	TopMemProcs    []MemProcEntry `json:"top_mem,omitempty"`
}

type cpuTimes struct {
	total uint64
	idle  uint64
}

type netSample struct {
	rx   uint64
	tx   uint64
	when time.Time
	name string
}

type diskIOSample struct {
	readSec  uint64
	writeSec uint64
	when     time.Time
}

type gpuDetails struct {
	name      string
	util      *float64
	temp      *float64
	power     *float64
	clockMHz  *int
	maxClkMHz *int
	memClkMHz *int
	fanPct    *int
	pstate    string
	memUsedGB *float64
	memTotGB  *float64
}

type SystemCollector struct {
	mu            sync.RWMutex
	prevCPU       cpuTimes
	hasCPU        bool
	prevCores     []cpuTimes
	prevNet       netSample
	hasNet        bool
	prevDiskIO    diskIOSample
	hasDiskIO     bool
	prevProcCPU   map[int]uint64
	prevProcTick  uint64
	topProcs      []ProcEntry
	topMemProcs   []MemProcEntry
	pingMs        *int
	gpu           gpuDetails
	gpuTotalCores *int
	hasNvidiaSMI  bool
}

func NewSystemCollector() *SystemCollector {
	_, err := exec.LookPath("nvidia-smi")
	c := &SystemCollector{
		prevProcCPU:  make(map[int]uint64),
		hasNvidiaSMI: err == nil,
	}
	if t, cores, ok := readAllCPUTimes(); ok {
		c.prevCPU = t
		c.prevCores = cores
		c.hasCPU = true
	}
	c.gpuTotalCores = detectGPUTotalCores(c.hasNvidiaSMI)
	return c
}

func (c *SystemCollector) Start(ctx context.Context, pingHostFn func() string) {
	go c.procLoop(ctx)
	go c.gpuLoop(ctx)
	go c.pingLoop(ctx, pingHostFn)
}

func (c *SystemCollector) Sample(hostLabel, netIface string) SystemSnapshot {
	host := strings.TrimSpace(hostLabel)
	if host == "" {
		h, _ := os.Hostname()
		host = h
	}

	cpuPct, activeCores, totalCores, perCore := c.sampleCPU()
	cpuTemp := readCPUTemp()
	cpuFreq := readCPUAvgFreqMHz()
	l1, l5, l15, threads := readLoadAvg()
	ramUsed, ramTotal, ramCached, swapUsed, swapTotal := readMemoryDetailsGB()
	down, up, rxTotGB, txTotGB, iface := c.sampleNet(netIface)
	diskPct, diskUsed, diskTotal, diskAvail := readDiskStats("/")
	diskRead, diskWrite := c.sampleDiskIO()
	sensors := readAllSensors()
	uptime := readUptimeSec()
	tcpConns := countTCPEstablished()
	localIP := readInterfaceIPv4(iface)

	c.mu.RLock()
	top := make([]ProcEntry, len(c.topProcs))
	copy(top, c.topProcs)
	topMem := make([]MemProcEntry, len(c.topMemProcs))
	copy(topMem, c.topMemProcs)
	ping := copyIntPtr(c.pingMs)
	g := c.gpu
	gpuTot := copyIntPtr(c.gpuTotalCores)
	c.mu.RUnlock()

	var gpuAct *int
	if gpuTot != nil && *gpuTot > 0 && g.util != nil {
		v := int(math.Round(float64(*gpuTot) * (*g.util) / 100.0))
		if v == 0 && *g.util >= 1.0 {
			v = 1
		}
		if v > *gpuTot {
			v = *gpuTot
		}
		gpuAct = &v
	}

	return SystemSnapshot{
		Host:           host,
		CPUPercent:     round1(cpuPct),
		CPUTemp:        cpuTemp,
		CPUActiveCores: activeCores,
		CPUTotalCores:  totalCores,
		CPUPerCore:     perCore,
		CPUFreqMHz:     cpuFreq,
		Load1:          l1,
		Load5:          l5,
		Load15:         l15,
		Threads:        threads,
		GPUName:        g.name,
		GPUUtil:        copyFloatPtr(g.util),
		GPUTemp:        copyFloatPtr(g.temp),
		GPUPower:       copyFloatPtr(g.power),
		GPUClockMHz:    copyIntPtr(g.clockMHz),
		GPUMaxClockMHz: copyIntPtr(g.maxClkMHz),
		GPUMemClockMHz: copyIntPtr(g.memClkMHz),
		GPUFanPct:      copyIntPtr(g.fanPct),
		GPUPState:      g.pstate,
		GPUActiveCores: gpuAct,
		GPUTotalCores:  gpuTot,
		GPUMemUsedGB:   copyFloatPtr(g.memUsedGB),
		GPUMemTotalGB:  copyFloatPtr(g.memTotGB),
		RAMUsedGB:      round2(ramUsed),
		RAMTotalGB:     round2(ramTotal),
		RAMCachedGB:    round2(ramCached),
		SwapUsedGB:     round2(swapUsed),
		SwapTotalGB:    round2(swapTotal),
		NetDownBps:     math.Max(0, down),
		NetUpBps:       math.Max(0, up),
		NetRxTotalGB:   round2(rxTotGB),
		NetTxTotalGB:   round2(txTotGB),
		NetIface:       iface,
		LocalIP:        localIP,
		TCPConns:       tcpConns,
		PingMs:         ping,
		DiskPercent:    diskPct,
		DiskUsedGB:     round1(diskUsed),
		DiskTotalGB:    round1(diskTotal),
		DiskAvailGB:    round1(diskAvail),
		DiskReadBps:    math.Max(0, diskRead),
		DiskWriteBps:   math.Max(0, diskWrite),
		Sensors:        sensors,
		UptimeSec:      uptime,
		TopProcs:       top,
		TopMemProcs:    topMem,
	}
}

func (c *SystemCollector) sampleCPU() (pct float64, activeCores int, totalCores int, perCore []int) {
	cur, curCores, ok := readAllCPUTimes()
	if !ok {
		return 0, 0, 0, nil
	}
	totalCores = len(curCores)
	perCore = make([]int, totalCores)

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasCPU {
		c.prevCPU = cur
		c.prevCores = curCores
		c.hasCPU = true
		return 0, 0, totalCores, perCore
	}
	dt := cur.total - c.prevCPU.total
	di := cur.idle - c.prevCPU.idle
	c.prevCPU = cur
	if dt > 0 {
		pct = clamp(float64(dt-di)*100.0/float64(dt), 0, 100)
	}
	if len(c.prevCores) == len(curCores) {
		for i := range curCores {
			cdt := curCores[i].total - c.prevCores[i].total
			cdi := curCores[i].idle - c.prevCores[i].idle
			if cdt > 0 {
				coreBusy := clamp(float64(cdt-cdi)*100.0/float64(cdt), 0, 100)
				perCore[i] = int(math.Round(coreBusy))
				if coreBusy >= 5.0 {
					activeCores++
				}
			}
		}
	}
	c.prevCores = curCores
	return pct, activeCores, totalCores, perCore
}

func parseCPULine(fields []string) (cpuTimes, bool) {
	if len(fields) < 5 {
		return cpuTimes{}, false
	}
	var vals []uint64
	for _, s := range fields[1:] {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			v = 0
		}
		vals = append(vals, v)
	}
	var total uint64
	for _, v := range vals {
		total += v
	}
	idle := vals[3]
	if len(vals) > 4 {
		idle += vals[4] // iowait
	}
	return cpuTimes{total: total, idle: idle}, true
}

func readAllCPUTimes() (cpuTimes, []cpuTimes, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}, nil, false
	}
	defer f.Close()
	var overall cpuTimes
	var hasOverall bool
	var cores []cpuTimes
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 || !strings.HasPrefix(fields[0], "cpu") {
			if hasOverall {
				break
			}
			continue
		}
		t, ok := parseCPULine(fields)
		if !ok {
			continue
		}
		if fields[0] == "cpu" {
			overall = t
			hasOverall = true
		} else {
			cores = append(cores, t)
		}
	}
	return overall, cores, hasOverall
}

func readCPUTimes() (cpuTimes, bool) {
	t, _, ok := readAllCPUTimes()
	return t, ok
}

func readCPUTemp() *float64 {
	priority := []string{"k10temp", "coretemp", "zenpower", "cpu_thermal", "x86_pkg_temp", "acpitz"}
	byName := map[string]float64{}

	entries, err := os.ReadDir("/sys/class/hwmon")
	if err != nil {
		return nil
	}
	for _, e := range entries {
		dir := filepath.Join("/sys/class/hwmon", e.Name())
		rawName, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(rawName))
		// Prefer Tctl / Tdie / Package id 0, fallback to temp1_input
		bestTemp := -1.0
		matches, _ := filepath.Glob(filepath.Join(dir, "temp*_input"))
		sort.Strings(matches)
		for _, m := range matches {
			raw, err := os.ReadFile(m)
			if err != nil {
				continue
			}
			mv, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
			if err != nil || mv <= 0 {
				continue
			}
			val := mv / 1000.0
			labelFile := strings.TrimSuffix(m, "_input") + "_label"
			lblBytes, _ := os.ReadFile(labelFile)
			lbl := strings.ToLower(strings.TrimSpace(string(lblBytes)))
			if strings.Contains(lbl, "tctl") || strings.Contains(lbl, "tdie") || strings.Contains(lbl, "package") {
				bestTemp = val
				break
			}
			if bestTemp < 0 {
				bestTemp = val
			}
		}
		if bestTemp > 0 {
			byName[name] = bestTemp
		}
	}
	for _, p := range priority {
		if v, ok := byName[p]; ok {
			v = round1(v)
			return &v
		}
	}
	return nil
}

func readMemoryDetailsGB() (used, total, cached, swapUsed, swapTotal float64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, 0, 0, 0
	}
	defer f.Close()
	var totalKB, availKB, cachedKB, buffersKB, swapTotKB, swapFreeKB float64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			totalKB = parseMeminfoKB(line)
		case strings.HasPrefix(line, "MemAvailable:"):
			availKB = parseMeminfoKB(line)
		case strings.HasPrefix(line, "Cached:"):
			cachedKB = parseMeminfoKB(line)
		case strings.HasPrefix(line, "Buffers:"):
			buffersKB = parseMeminfoKB(line)
		case strings.HasPrefix(line, "SwapTotal:"):
			swapTotKB = parseMeminfoKB(line)
		case strings.HasPrefix(line, "SwapFree:"):
			swapFreeKB = parseMeminfoKB(line)
		}
	}
	if totalKB <= 0 {
		return 0, 0, 0, 0, 0
	}
	const kbPerGB = 1024.0 * 1024.0
	return (totalKB - availKB) / kbPerGB,
		totalKB / kbPerGB,
		(cachedKB + buffersKB) / kbPerGB,
		math.Max(0, swapTotKB-swapFreeKB) / kbPerGB,
		swapTotKB / kbPerGB
}

func readCPUAvgFreqMHz() int {
	files, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	if len(files) == 0 {
		return 0
	}
	var sum float64
	var n int
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		khz, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err == nil && khz > 0 {
			sum += khz / 1000.0
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return int(math.Round(sum / float64(n)))
}

func readLoadAvg() (l1, l5, l15 float64, threads int) {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0, 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) >= 3 {
		l1, _ = strconv.ParseFloat(fields[0], 64)
		l5, _ = strconv.ParseFloat(fields[1], 64)
		l15, _ = strconv.ParseFloat(fields[2], 64)
	}
	if len(fields) >= 4 {
		if _, right, ok := strings.Cut(fields[3], "/"); ok {
			threads, _ = strconv.Atoi(right)
		}
	}
	return round2(l1), round2(l5), round2(l15), threads
}

func (c *SystemCollector) sampleDiskIO() (readBps, writeBps float64) {
	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var rSec, wSec uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		name := fields[2]
		if !isWholePhysicalDisk(name) {
			continue
		}
		rs, _ := strconv.ParseUint(fields[5], 10, 64)
		ws, _ := strconv.ParseUint(fields[9], 10, 64)
		rSec += rs
		wSec += ws
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasDiskIO {
		c.prevDiskIO = diskIOSample{readSec: rSec, writeSec: wSec, when: now}
		c.hasDiskIO = true
		return 0, 0
	}
	dt := now.Sub(c.prevDiskIO.when).Seconds()
	if dt <= 0.05 {
		return 0, 0
	}
	var dr, dw uint64
	if rSec >= c.prevDiskIO.readSec {
		dr = rSec - c.prevDiskIO.readSec
	}
	if wSec >= c.prevDiskIO.writeSec {
		dw = wSec - c.prevDiskIO.writeSec
	}
	c.prevDiskIO = diskIOSample{readSec: rSec, writeSec: wSec, when: now}
	return float64(dr) * 512.0 / dt, float64(dw) * 512.0 / dt
}

func isWholePhysicalDisk(name string) bool {
	if strings.HasPrefix(name, "nvme") && !strings.Contains(name, "p") {
		return true
	}
	if (strings.HasPrefix(name, "sd") || strings.HasPrefix(name, "vd")) && len(name) == 3 {
		return true
	}
	return false
}

func readAllSensors() []SensorTemp {
	entries, err := os.ReadDir("/sys/class/hwmon")
	if err != nil {
		return nil
	}
	var out []SensorTemp
	nvmeIdx := 0
	for _, e := range entries {
		dir := filepath.Join("/sys/class/hwmon", e.Name())
		rawName, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(rawName))
		rawTemp, err := os.ReadFile(filepath.Join(dir, "temp1_input"))
		if err != nil {
			continue
		}
		mv, err := strconv.ParseFloat(strings.TrimSpace(string(rawTemp)), 64)
		if err != nil || mv <= 0 || mv > 150000 {
			continue
		}
		temp := round1(mv / 1000.0)
		label := ""
		switch name {
		case "nvme":
			nvmeIdx++
			label = fmt.Sprintf("NVMe %d", nvmeIdx)
		case "gigabyte_wmi", "nct6775", "it87", "asus-ec-sensors":
			label = "主板"
		case "mt7921_phy0", "iwlwifi_1":
			label = "Wi-Fi"
		case "prom21_xhci":
			label = "芯片组"
		case "amdgpu":
			label = "核显"
		}
		if label != "" {
			out = append(out, SensorTemp{Label: label, Temp: temp})
		}
	}
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func countTCPEstablished() int {
	count := 0
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for i := 0; sc.Scan(); i++ {
			if i == 0 {
				continue
			}
			fields := strings.Fields(sc.Text())
			if len(fields) >= 4 && fields[3] == "01" {
				count++
			}
		}
		_ = f.Close()
	}
	return count
}

func readInterfaceIPv4(ifaceName string) string {
	if ifaceName == "" {
		return ""
	}
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP != nil {
			if ip4 := ipNet.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
				return ip4.String()
			}
		}
	}
	return ""
}

func parseMeminfoKB(line string) float64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[1], 64)
	return v
}

func (c *SystemCollector) sampleNet(preferred string) (down, up, rxTotGB, txTotGB float64, iface string) {
	stats := readNetDev()
	if len(stats) == 0 {
		return 0, 0, 0, 0, ""
	}
	chosen := strings.TrimSpace(preferred)
	if chosen == "" || stats[chosen] == nil {
		chosen = pickBestInterface(stats)
	}
	cur := stats[chosen]
	if cur == nil {
		return 0, 0, 0, 0, ""
	}
	const gib = 1024.0 * 1024.0 * 1024.0
	rxTotGB = float64(cur[0]) / gib
	txTotGB = float64(cur[1]) / gib
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasNet || c.prevNet.name != chosen {
		c.prevNet = netSample{rx: cur[0], tx: cur[1], when: now, name: chosen}
		c.hasNet = true
		return 0, 0, rxTotGB, txTotGB, chosen
	}
	dt := now.Sub(c.prevNet.when).Seconds()
	if dt <= 0.05 {
		return 0, 0, rxTotGB, txTotGB, chosen
	}
	var drx, dtx uint64
	if cur[0] >= c.prevNet.rx {
		drx = cur[0] - c.prevNet.rx
	}
	if cur[1] >= c.prevNet.tx {
		dtx = cur[1] - c.prevNet.tx
	}
	c.prevNet = netSample{rx: cur[0], tx: cur[1], when: now, name: chosen}
	return float64(drx) / dt, float64(dtx) / dt, rxTotGB, txTotGB, chosen
}

func readNetDev() map[string]*[2]uint64 {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return nil
	}
	defer f.Close()
	out := make(map[string]*[2]uint64)
	sc := bufio.NewScanner(f)
	for i := 0; sc.Scan(); i++ {
		if i < 2 {
			continue
		}
		parts := strings.SplitN(sc.Text(), ":", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		fields := strings.Fields(parts[1])
		if len(fields) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(fields[0], 10, 64)
		tx, _ := strconv.ParseUint(fields[8], 10, 64)
		out[name] = &[2]uint64{rx, tx}
	}
	return out
}

func isVirtualInterface(name string) bool {
	prefixes := []string{"lo", "docker", "br-", "veth", "virbr", "tailscale", "tun", "tap", "wg", "Meta", "mihomo", "clash", "zt"}
	for _, p := range prefixes {
		if name == p || strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func isInterfaceUp(name string) bool {
	raw, err := os.ReadFile(filepath.Join("/sys/class/net", name, "operstate"))
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(raw)) == "up"
}

func pickBestInterface(stats map[string]*[2]uint64) string {
	var bestPhys string
	var bestPhysTraffic uint64
	var bestAny string
	var bestAnyTraffic uint64

	for name, pair := range stats {
		if name == "lo" {
			continue
		}
		traffic := pair[0] + pair[1]
		if !isVirtualInterface(name) && isInterfaceUp(name) {
			if bestPhys == "" || traffic > bestPhysTraffic {
				bestPhys = name
				bestPhysTraffic = traffic
			}
		}
		if bestAny == "" || traffic > bestAnyTraffic {
			bestAny = name
			bestAnyTraffic = traffic
		}
	}
	if bestPhys != "" {
		return bestPhys
	}
	return bestAny
}

func readDiskStats(path string) (pct int, usedGB, totalGB, availGB float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil || st.Blocks == 0 {
		return 0, 0, 0, 0
	}
	bsize := float64(st.Bsize)
	const gib = 1024.0 * 1024.0 * 1024.0
	used := st.Blocks - st.Bfree
	denom := used + st.Bavail
	if denom == 0 {
		denom = st.Blocks
	}
	pct = int(math.Round(float64(used) * 100.0 / float64(denom)))
	usedGB = float64(used) * bsize / gib
	totalGB = float64(st.Blocks) * bsize / gib
	availGB = float64(st.Bavail) * bsize / gib
	return pct, usedGB, totalGB, availGB
}

func readUptimeSec() int64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return int64(v)
}

func (c *SystemCollector) procLoop(ctx context.Context) {
	c.sampleTopProcs()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.sampleTopProcs()
		}
	}
}

func (c *SystemCollector) sampleTopProcs() {
	tot, ok := readCPUTimes()
	if !ok {
		return
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}

	curMap := make(map[int]uint64, len(entries))
	names := make(map[int]string, len(entries))
	rssPages := make(map[int]uint64, len(entries))
	pageSize := uint64(os.Getpagesize())
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		ticks, rss, comm, ok := readProcStat(pid)
		if !ok {
			continue
		}
		curMap[pid] = ticks
		names[pid] = comm
		rssPages[pid] = rss
	}

	// Aggregate top RAM processes by normalized app name
	type memAgg struct {
		bytes uint64
		count int
	}
	memGroups := make(map[string]*memAgg)
	for pid, rss := range rssPages {
		if rss == 0 {
			continue
		}
		name := normalizeProcName(names[pid])
		g := memGroups[name]
		if g == nil {
			g = &memAgg{}
			memGroups[name] = g
		}
		g.bytes += rss * pageSize
		g.count++
	}
	memList := make([]MemProcEntry, 0, len(memGroups))
	for name, g := range memGroups {
		mb := float64(g.bytes) / (1024.0 * 1024.0)
		if mb < 20.0 {
			continue
		}
		display := name
		if len([]rune(display)) > 24 {
			display = string([]rune(display)[:24])
		}
		if g.count > 1 {
			display = fmt.Sprintf("%s ×%d", display, g.count)
		}
		memList = append(memList, MemProcEntry{Name: display, MemMB: round1(mb)})
	}
	sort.Slice(memList, func(i, j int) bool {
		if memList[i].MemMB == memList[j].MemMB {
			return memList[i].Name < memList[j].Name
		}
		return memList[i].MemMB > memList[j].MemMB
	})
	if len(memList) > 8 {
		memList = memList[:8]
	}

	c.mu.Lock()
	prevMap := c.prevProcCPU
	prevTotal := c.prevProcTick
	c.prevProcCPU = curMap
	c.prevProcTick = tot.total
	c.topMemProcs = memList
	c.mu.Unlock()

	if prevTotal == 0 || tot.total <= prevTotal {
		return
	}
	totalDelta := float64(tot.total - prevTotal)

	type agg struct {
		cpu   float64
		count int
	}
	groups := make(map[string]*agg)
	for pid, curTicks := range curMap {
		prevTicks, exists := prevMap[pid]
		if !exists || curTicks < prevTicks {
			continue
		}
		pct := float64(curTicks-prevTicks) * 100.0 / totalDelta
		name := normalizeProcName(names[pid])
		g := groups[name]
		if g == nil {
			g = &agg{}
			groups[name] = g
		}
		g.cpu += pct
		g.count++
	}

	list := make([]ProcEntry, 0, len(groups))
	for name, g := range groups {
		if g.cpu < 0.05 {
			continue
		}
		display := name
		if len([]rune(display)) > 24 {
			display = string([]rune(display)[:24])
		}
		if g.count > 1 {
			display = fmt.Sprintf("%s ×%d", display, g.count)
		}
		list = append(list, ProcEntry{Name: display, CPU: round1(g.cpu)})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].CPU == list[j].CPU {
			return list[i].Name < list[j].Name
		}
		return list[i].CPU > list[j].CPU
	})
	if len(list) > 9 {
		list = list[:9]
	}

	c.mu.Lock()
	c.topProcs = list
	c.mu.Unlock()
}

func readProcStat(pid int) (uint64, uint64, string, bool) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, "", false
	}
	s := string(raw)
	lp := strings.IndexByte(s, '(')
	rp := strings.LastIndexByte(s, ')')
	if lp < 0 || rp <= lp || rp+2 >= len(s) {
		return 0, 0, "", false
	}
	comm := s[lp+1 : rp]
	rest := strings.Fields(s[rp+2:])
	// rest[0] is state (field 3), utime=field 14 (idx 11), stime=field 15 (idx 12), rss=field 24 (idx 21)
	if len(rest) < 22 {
		return 0, 0, "", false
	}
	utime, err1 := strconv.ParseUint(rest[11], 10, 64)
	stime, err2 := strconv.ParseUint(rest[12], 10, 64)
	rss, _ := strconv.ParseUint(rest[21], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, "", false
	}
	return utime + stime, rss, comm, true
}

func normalizeProcName(name string) string {
	switch name {
	case "plasmashell":
		return "Plasma"
	case "wechat":
		return "微信"
	case "chatgpt":
		return "ChatGPT"
	case "msedge":
		return "Edge"
	case "chromium":
		return "Chromium"
	case "firefox":
		return "Firefox"
	case "python3":
		return "python"
	}
	return name
}

func (c *SystemCollector) gpuLoop(ctx context.Context) {
	c.sampleGPU(ctx)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.sampleGPU(ctx)
		}
	}
}

func (c *SystemCollector) sampleGPU(ctx context.Context) {
	var g gpuDetails
	if c.hasNvidiaSMI {
		g = readNvidiaGPU(ctx)
	}
	if g.util == nil && g.temp == nil {
		g = readAMDGPU()
	}
	c.mu.Lock()
	c.gpu = g
	c.mu.Unlock()
}

func detectGPUTotalCores(hasNvidia bool) *int {
	if hasNvidia {
		if py, err := exec.LookPath("python3"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			code := "import ctypes; l=ctypes.CDLL('libcuda.so.1'); l.cuInit(0); d=ctypes.c_int(); l.cuDeviceGet(ctypes.byref(d),0); v=ctypes.c_int(); l.cuDeviceGetAttribute(ctypes.byref(v),16,d); print(v.value)"
			if out, err := exec.CommandContext(ctx, py, "-c", code).Output(); err == nil {
				if v, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && v > 0 {
					return &v
				}
			}
		}
	}
	// Fallback: AMD KFD topology compute units (simd_count / simd_per_cu)
	propsFiles, _ := filepath.Glob("/sys/class/kfd/kfd/topology/nodes/*/properties")
	for _, pf := range propsFiles {
		raw, err := os.ReadFile(pf)
		if err != nil {
			continue
		}
		var simd, perCU int
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			switch fields[0] {
			case "simd_count":
				simd, _ = strconv.Atoi(fields[1])
			case "simd_per_cu":
				perCU, _ = strconv.Atoi(fields[1])
			}
		}
		if simd > 0 {
			if perCU <= 0 {
				perCU = 4
			}
			cu := simd / perCU
			if cu > 0 {
				return &cu
			}
		}
	}
	return nil
}

func shortenGPUName(name string) string {
	name = strings.TrimSpace(name)
	for _, prefix := range []string{"NVIDIA GeForce ", "NVIDIA ", "AMD Radeon ", "Intel "} {
		if strings.HasPrefix(name, prefix) {
			return strings.TrimPrefix(name, prefix)
		}
	}
	return name
}

func readNvidiaGPU(ctx context.Context) gpuDetails {
	var g gpuDetails
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "nvidia-smi",
		"--query-gpu=name,utilization.gpu,temperature.gpu,power.draw,memory.used,memory.total,clocks.gr,clocks.max.gr,clocks.mem,fan.speed,pstate",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return g
	}
	line := strings.Split(strings.TrimSpace(string(out)), "\n")[0]
	parts := strings.Split(line, ",")
	if len(parts) < 6 {
		return g
	}
	g.name = shortenGPUName(parts[0])
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil {
		v = round1(v)
		g.util = &v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil {
		v = round1(v)
		g.temp = &v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64); err == nil {
		v = round1(v)
		g.power = &v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[4]), 64); err == nil {
		v = round2(v / 1024.0)
		g.memUsedGB = &v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[5]), 64); err == nil {
		v = round2(v / 1024.0)
		g.memTotGB = &v
	}
	if len(parts) >= 11 {
		if v, err := strconv.Atoi(strings.TrimSpace(parts[6])); err == nil && v >= 0 {
			g.clockMHz = &v
		}
		if v, err := strconv.Atoi(strings.TrimSpace(parts[7])); err == nil && v > 0 {
			g.maxClkMHz = &v
		}
		if v, err := strconv.Atoi(strings.TrimSpace(parts[8])); err == nil && v >= 0 {
			g.memClkMHz = &v
		}
		if v, err := strconv.Atoi(strings.TrimSpace(parts[9])); err == nil && v >= 0 {
			g.fanPct = &v
		}
		ps := strings.TrimSpace(parts[10])
		if ps != "" && ps != "[N/A]" {
			g.pstate = ps
		}
	}
	return g
}

func readAMDGPU() gpuDetails {
	var g gpuDetails
	busyFiles, _ := filepath.Glob("/sys/class/drm/card*/device/gpu_busy_percent")
	for _, bf := range busyFiles {
		raw, err := os.ReadFile(bf)
		if err == nil {
			if v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); err == nil {
				v = round1(v)
				g.util = &v
				g.name = "AMD GPU"
				devDir := filepath.Dir(bf)
				if uRaw, err := os.ReadFile(filepath.Join(devDir, "mem_info_vram_used")); err == nil {
					if b, err := strconv.ParseFloat(strings.TrimSpace(string(uRaw)), 64); err == nil {
						v := round2(b / (1024.0 * 1024.0 * 1024.0))
						g.memUsedGB = &v
					}
				}
				if tRaw, err := os.ReadFile(filepath.Join(devDir, "mem_info_vram_total")); err == nil {
					if b, err := strconv.ParseFloat(strings.TrimSpace(string(tRaw)), 64); err == nil {
						v := round2(b / (1024.0 * 1024.0 * 1024.0))
						g.memTotGB = &v
					}
				}
				break
			}
		}
	}
	entries, _ := os.ReadDir("/sys/class/hwmon")
	for _, e := range entries {
		dir := filepath.Join("/sys/class/hwmon", e.Name())
		nameBytes, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil || strings.TrimSpace(string(nameBytes)) != "amdgpu" {
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "temp1_input")); err == nil {
			if mv, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); err == nil && mv > 0 {
				v := round1(mv / 1000.0)
				g.temp = &v
			}
		}
		for _, pf := range []string{"power1_average", "power1_input"} {
			if raw, err := os.ReadFile(filepath.Join(dir, pf)); err == nil {
				if uw, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); err == nil && uw >= 0 {
					v := round1(uw / 1_000_000.0)
					g.power = &v
					break
				}
			}
		}
		break
	}
	return g
}

func (c *SystemCollector) pingLoop(ctx context.Context, hostFn func() string) {
	doPing := func() {
		host := strings.TrimSpace(hostFn())
		if host == "" {
			c.mu.Lock()
			c.pingMs = nil
			c.mu.Unlock()
			return
		}
		tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(tctx, "ping", "-c", "1", "-W", "1", host).Output()
		if err != nil {
			return
		}
		ms := parsePingMs(string(out))
		c.mu.Lock()
		c.pingMs = ms
		c.mu.Unlock()
	}
	doPing()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			doPing()
		}
	}
}

func parsePingMs(output string) *int {
	idx := strings.Index(output, "time=")
	if idx < 0 {
		return nil
	}
	sub := output[idx+5:]
	end := strings.IndexAny(sub, " \t\r\n")
	if end > 0 {
		sub = sub[:end]
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(sub), 64)
	if err != nil {
		return nil
	}
	ms := int(math.Round(v))
	return &ms
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
func copyIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
func copyFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
