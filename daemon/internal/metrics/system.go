package metrics

import (
	"bufio"
	"context"
	"fmt"
	"math"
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

type SystemSnapshot struct {
	Host        string      `json:"host"`
	CPUPercent  float64     `json:"cpu"`
	CPUTemp     *float64    `json:"cpu_temp,omitempty"`
	GPUUtil     *float64    `json:"gpu_util,omitempty"`
	GPUTemp     *float64    `json:"gpu_temp,omitempty"`
	GPUPower    *float64    `json:"gpu_power,omitempty"`
	RAMUsedGB   float64     `json:"ram_used_gb"`
	RAMTotalGB  float64     `json:"ram_total_gb"`
	NetDownBps  float64     `json:"net_down_bps"`
	NetUpBps    float64     `json:"net_up_bps"`
	NetIface    string      `json:"net_iface"`
	PingMs      *int        `json:"ping_ms,omitempty"`
	DiskPercent int         `json:"disk"`
	UptimeSec   int64       `json:"up"`
	TopProcs    []ProcEntry `json:"top,omitempty"`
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

type SystemCollector struct {
	mu           sync.RWMutex
	prevCPU      cpuTimes
	hasCPU       bool
	prevNet      netSample
	hasNet       bool
	prevProcCPU  map[int]uint64
	prevProcTick uint64
	topProcs     []ProcEntry
	pingMs       *int
	gpuUtil      *float64
	gpuTemp      *float64
	gpuPower     *float64
	hasNvidiaSMI bool
}

func NewSystemCollector() *SystemCollector {
	_, err := exec.LookPath("nvidia-smi")
	c := &SystemCollector{
		prevProcCPU:  make(map[int]uint64),
		hasNvidiaSMI: err == nil,
	}
	if t, ok := readCPUTimes(); ok {
		c.prevCPU = t
		c.hasCPU = true
	}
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

	cpuPct := c.sampleCPU()
	cpuTemp := readCPUTemp()
	ramUsed, ramTotal := readMemoryGB()
	down, up, iface := c.sampleNet(netIface)
	diskPct := readDiskPercent("/")
	uptime := readUptimeSec()

	c.mu.RLock()
	top := make([]ProcEntry, len(c.topProcs))
	copy(top, c.topProcs)
	ping := copyIntPtr(c.pingMs)
	gu := copyFloatPtr(c.gpuUtil)
	gt := copyFloatPtr(c.gpuTemp)
	gp := copyFloatPtr(c.gpuPower)
	c.mu.RUnlock()

	return SystemSnapshot{
		Host:        host,
		CPUPercent:  round1(cpuPct),
		CPUTemp:     cpuTemp,
		GPUUtil:     gu,
		GPUTemp:     gt,
		GPUPower:    gp,
		RAMUsedGB:   round2(ramUsed),
		RAMTotalGB:  round2(ramTotal),
		NetDownBps:  math.Max(0, down),
		NetUpBps:    math.Max(0, up),
		NetIface:    iface,
		PingMs:      ping,
		DiskPercent: diskPct,
		UptimeSec:   uptime,
		TopProcs:    top,
	}
}

func (c *SystemCollector) sampleCPU() float64 {
	cur, ok := readCPUTimes()
	if !ok {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasCPU {
		c.prevCPU = cur
		c.hasCPU = true
		return 0
	}
	dt := cur.total - c.prevCPU.total
	di := cur.idle - c.prevCPU.idle
	c.prevCPU = cur
	if dt == 0 {
		return 0
	}
	busy := float64(dt-di) * 100.0 / float64(dt)
	return clamp(busy, 0, 100)
}

func readCPUTimes() (cpuTimes, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return cpuTimes{}, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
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

func readMemoryGB() (used, total float64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var totalKB, availKB float64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "MemTotal:") {
			totalKB = parseMeminfoKB(line)
		} else if strings.HasPrefix(line, "MemAvailable:") {
			availKB = parseMeminfoKB(line)
		}
	}
	if totalKB <= 0 {
		return 0, 0
	}
	const kbPerGB = 1024.0 * 1024.0
	return (totalKB - availKB) / kbPerGB, totalKB / kbPerGB
}

func parseMeminfoKB(line string) float64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[1], 64)
	return v
}

func (c *SystemCollector) sampleNet(preferred string) (down, up float64, iface string) {
	stats := readNetDev()
	if len(stats) == 0 {
		return 0, 0, ""
	}
	chosen := strings.TrimSpace(preferred)
	if chosen == "" || stats[chosen] == nil {
		chosen = pickBestInterface(stats)
	}
	cur := stats[chosen]
	if cur == nil {
		return 0, 0, ""
	}
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasNet || c.prevNet.name != chosen {
		c.prevNet = netSample{rx: cur[0], tx: cur[1], when: now, name: chosen}
		c.hasNet = true
		return 0, 0, chosen
	}
	dt := now.Sub(c.prevNet.when).Seconds()
	if dt <= 0.05 {
		return 0, 0, chosen
	}
	var drx, dtx uint64
	if cur[0] >= c.prevNet.rx {
		drx = cur[0] - c.prevNet.rx
	}
	if cur[1] >= c.prevNet.tx {
		dtx = cur[1] - c.prevNet.tx
	}
	c.prevNet = netSample{rx: cur[0], tx: cur[1], when: now, name: chosen}
	return float64(drx) / dt, float64(dtx) / dt, chosen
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

func readDiskPercent(path string) int {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil || st.Blocks == 0 {
		return 0
	}
	used := st.Blocks - st.Bfree
	// Match df semantics using non-root available blocks when valid
	denom := used + st.Bavail
	if denom == 0 {
		denom = st.Blocks
	}
	return int(math.Round(float64(used) * 100.0 / float64(denom)))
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
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		ticks, comm, ok := readProcStat(pid)
		if !ok {
			continue
		}
		curMap[pid] = ticks
		names[pid] = comm
	}

	c.mu.Lock()
	prevMap := c.prevProcCPU
	prevTotal := c.prevProcTick
	c.prevProcCPU = curMap
	c.prevProcTick = tot.total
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

func readProcStat(pid int) (uint64, string, bool) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, "", false
	}
	s := string(raw)
	lp := strings.IndexByte(s, '(')
	rp := strings.LastIndexByte(s, ')')
	if lp < 0 || rp <= lp || rp+2 >= len(s) {
		return 0, "", false
	}
	comm := s[lp+1 : rp]
	rest := strings.Fields(s[rp+2:])
	// rest[0] is state (field 3), utime is field 14 -> index 11, stime is field 15 -> index 12
	if len(rest) < 13 {
		return 0, "", false
	}
	utime, err1 := strconv.ParseUint(rest[11], 10, 64)
	stime, err2 := strconv.ParseUint(rest[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, "", false
	}
	return utime + stime, comm, true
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
	var util, temp, power *float64
	if c.hasNvidiaSMI {
		util, temp, power = readNvidiaGPU(ctx)
	}
	if util == nil && temp == nil {
		util, temp, power = readAMDGPU()
	}
	c.mu.Lock()
	c.gpuUtil = util
	c.gpuTemp = temp
	c.gpuPower = power
	c.mu.Unlock()
}

func readNvidiaGPU(ctx context.Context) (util, temp, power *float64) {
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(tctx, "nvidia-smi",
		"--query-gpu=utilization.gpu,temperature.gpu,power.draw",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil, nil, nil
	}
	line := strings.Split(strings.TrimSpace(string(out)), "\n")[0]
	parts := strings.Split(line, ",")
	if len(parts) < 3 {
		return nil, nil, nil
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil {
		v = round1(v)
		util = &v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil {
		v = round1(v)
		temp = &v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil {
		v = round1(v)
		power = &v
	}
	return util, temp, power
}

func readAMDGPU() (util, temp, power *float64) {
	// Busy percent from drm sysfs
	busyFiles, _ := filepath.Glob("/sys/class/drm/card*/device/gpu_busy_percent")
	for _, bf := range busyFiles {
		raw, err := os.ReadFile(bf)
		if err == nil {
			if v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); err == nil {
				v = round1(v)
				util = &v
				break
			}
		}
	}
	// Temp & power from amdgpu hwmon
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
				temp = &v
			}
		}
		for _, pf := range []string{"power1_average", "power1_input"} {
			if raw, err := os.ReadFile(filepath.Join(dir, pf)); err == nil {
				if uw, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); err == nil && uw >= 0 {
					v := round1(uw / 1_000_000.0)
					power = &v
					break
				}
			}
		}
		break
	}
	return util, temp, power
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
