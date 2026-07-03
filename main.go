package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/xuri/excelize/v2"
)

const (
	endpoint               = "https://s6.tuoitre.vn/api/diem-thi-thpt.htm"
	defaultStartSBD        = 24000001
	defaultEndSBD          = 24044060
	defaultSBDWidth        = 8
	defaultRegionLimit     = 200000
	defaultStopEmptyStreak = 10000
)

type province struct {
	Code string
	Name string
}

type scanRange struct {
	Code         string
	Name         string
	Start        int
	End          int
	PlannedEnd   int
	StoppedEarly bool
	StopReason   string
}

type collectResult struct {
	ScannedEnd   int
	StoppedEarly bool
	StopReason   string
}

var defaultProvinces = []province{
	{Code: "01", Name: "Thành phố Hà Nội"},
	{Code: "04", Name: "Tỉnh Cao Bằng"},
	{Code: "08", Name: "Tỉnh Tuyên Quang"},
	{Code: "11", Name: "Tỉnh Điện Biên"},
	{Code: "12", Name: "Tỉnh Lai Châu"},
	{Code: "14", Name: "Tỉnh Sơn La"},
	{Code: "15", Name: "Tỉnh Lào Cai"},
	{Code: "19", Name: "Tỉnh Thái Nguyên"},
	{Code: "20", Name: "Tỉnh Lạng Sơn"},
	{Code: "22", Name: "Tỉnh Quảng Ninh"},
	{Code: "24", Name: "Tỉnh Bắc Ninh"},
	{Code: "25", Name: "Tỉnh Phú Thọ"},
	{Code: "31", Name: "Thành phố Hải Phòng"},
	{Code: "33", Name: "Tỉnh Hưng Yên"},
	{Code: "37", Name: "Tỉnh Ninh Bình"},
	{Code: "38", Name: "Tỉnh Thanh Hóa"},
	{Code: "40", Name: "Tỉnh Nghệ An"},
	{Code: "42", Name: "Tỉnh Hà Tĩnh"},
	{Code: "44", Name: "Tỉnh Quảng Trị"},
	{Code: "46", Name: "Thành phố Huế"},
	{Code: "48", Name: "Thành phố Đà Nẵng"},
	{Code: "51", Name: "Tỉnh Quảng Ngãi"},
	{Code: "52", Name: "Tỉnh Gia Lai"},
	{Code: "56", Name: "Tỉnh Khánh Hòa"},
	{Code: "66", Name: "Tỉnh Đắk Lắk"},
	{Code: "68", Name: "Tỉnh Lâm Đồng"},
	{Code: "75", Name: "Tỉnh Đồng Nai"},
	{Code: "79", Name: "Thành phố Hồ Chí Minh"},
	{Code: "80", Name: "Tỉnh Tây Ninh"},
	{Code: "82", Name: "Tỉnh Đồng Tháp"},
	{Code: "86", Name: "Tỉnh Vĩnh Long"},
	{Code: "91", Name: "Tỉnh An Giang"},
	{Code: "92", Name: "Thành phố Cần Thơ"},
	{Code: "96", Name: "Tỉnh Cà Mau"},
	{Code: "99", Name: "Cục Quân huấn - Nhà trường, Bộ Quốc phòng"},
}

type score struct {
	SBD      string `json:"SOBAODANH"`
	Toan     string `json:"TOAN"`
	Van      string `json:"VA"`
	Ly       string `json:"LI"`
	Hoa      string `json:"HO"`
	Sinh     string `json:"SI"`
	Su       string `json:"SU"`
	Dia      string `json:"DI"`
	KTPL     string `json:"KTPL"`
	Tin      string `json:"TI"`
	CNCN     string `json:"CNCN"`
	CNNN     string `json:"CNNN"`
	NgoaiNgu string `json:"NN"`
	MonNN    string `json:"MON_NN"`
	NgaySinh string `json:"NGAY_SINH"`
	FileName string `json:"file_name"`
}

type apiResponse struct {
	Data    []score `json:"data"`
	Total   int     `json:"total"`
	Success bool    `json:"success"`
}

type checkpoint struct {
	SBD     int    `json:"sbd"`
	Status  string `json:"status"` // found, empty, failed
	Score   *score `json:"score,omitempty"`
	Error   string `json:"error,omitempty"`
	Checked string `json:"checked_at"`
}

type config struct {
	start           int
	end             int
	sbdWidth        int
	year            int
	workers         int
	retries         int
	timeout         time.Duration
	checkpoint      string
	output          string
	userAgent       string
	maxBodySize     int64
	allRegions      bool
	regionLimit     int
	regionOutputDir string
	stopEmptyStreak int
}

type sbdFlag struct {
	value int
	width int
}

func main() {
	cfg := parseFlags()
	if err := run(cfg); err != nil {
		log.Fatal(err)
	}
}

func parseFlags() config {
	var cfg config
	startFlag := newSBDFlag(defaultStartSBD)
	endFlag := newSBDFlag(defaultEndSBD)
	flag.Var(startFlag, "start", "Số báo danh bắt đầu")
	flag.Var(endFlag, "end", "Số báo danh kết thúc")
	flag.IntVar(&cfg.year, "year", 2026, "Năm thi")
	flag.IntVar(&cfg.workers, "workers", 12, "Số request chạy đồng thời")
	flag.IntVar(&cfg.retries, "retries", 7, "Số lần thử tối đa cho mỗi SBD")
	flag.DurationVar(&cfg.timeout, "timeout", 15*time.Second, "Timeout cho mỗi request")
	flag.StringVar(&cfg.checkpoint, "checkpoint", "diemthi-checkpoint.jsonl", "File checkpoint")
	flag.StringVar(&cfg.output, "output", "diem-thi-2026.xlsx", "File Excel đầu ra")
	flag.BoolVar(&cfg.allRegions, "all-regions", false, "Quét toàn bộ danh sách mã vùng tích hợp sẵn")
	flag.IntVar(&cfg.regionLimit, "region-limit", defaultRegionLimit, "Số SBD tối đa mỗi vùng khi dùng -all-regions")
	flag.StringVar(&cfg.regionOutputDir, "region-output-dir", "", "Thư mục lưu Excel từng vùng khi dùng -all-regions")
	flag.IntVar(&cfg.stopEmptyStreak, "stop-empty-streak", defaultStopEmptyStreak, "Dừng sớm khi gặp N SBD liên tiếp không có dữ liệu (0 để tắt)")
	flag.Parse()
	cfg.start = startFlag.value
	cfg.end = endFlag.value
	cfg.sbdWidth = maxInt(defaultSBDWidth, startFlag.width, endFlag.width)
	cfg.userAgent = "Mozilla/5.0 (compatible; DiemThiCollector/1.0)"
	cfg.maxBodySize = 2 << 20
	return cfg
}

func newSBDFlag(defaultValue int) *sbdFlag {
	return &sbdFlag{
		value: defaultValue,
		width: maxInt(defaultSBDWidth, len(strconv.Itoa(defaultValue))),
	}
}

func (value *sbdFlag) String() string {
	if value == nil {
		return ""
	}
	return formatSBD(value.value, value.width)
}

func (value *sbdFlag) Set(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("SBD không được để trống")
	}
	if !isDigits(raw) {
		return errors.New("SBD chỉ được chứa chữ số 0-9")
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("SBD không hợp lệ: %w", err)
	}
	value.value = parsed
	value.width = len(raw)
	return nil
}

func (cfg config) formatSBD(sbd int) string {
	return formatSBD(sbd, cfg.sbdWidth)
}

func formatSBD(sbd, width int) string {
	text := strconv.Itoa(sbd)
	if len(text) >= width {
		return text
	}
	return strings.Repeat("0", width-len(text)) + text
}

func normalizeSBD(text string, fallback int, width int) string {
	if text == "" {
		return formatSBD(fallback, width)
	}
	if len(text) >= width || !isDigits(text) {
		return text
	}
	return strings.Repeat("0", width-len(text)) + text
}

func isDigits(value string) bool {
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return value != ""
}

func maxInt(values ...int) int {
	maximum := values[0]
	for _, value := range values[1:] {
		if value > maximum {
			maximum = value
		}
	}
	return maximum
}

func run(cfg config) error {
	if cfg.allRegions {
		return runAllRegions(cfg)
	}
	_, err := runRange(cfg, scanRange{
		Start:      cfg.start,
		End:        cfg.end,
		PlannedEnd: cfg.end,
	})
	return err
}

func runAllRegions(cfg config) error {
	if cfg.regionLimit < 1 {
		return errors.New("region-limit phải lớn hơn 0")
	}
	if cfg.regionOutputDir == "" {
		cfg.regionOutputDir = defaultRegionOutputDir(cfg.output)
	}
	if err := os.MkdirAll(cfg.regionOutputDir, 0o755); err != nil {
		return fmt.Errorf("tạo thư mục Excel từng vùng: %w", err)
	}

	ranges := make([]scanRange, 0, len(defaultProvinces))
	for _, province := range defaultProvinces {
		start, end, err := regionBounds(province.Code, cfg.regionLimit)
		if err != nil {
			return err
		}

		regionCfg := cfg
		regionCfg.start = start
		regionCfg.end = end
		regionCfg.sbdWidth = defaultSBDWidth
		regionCfg.output = filepath.Join(
			cfg.regionOutputDir,
			fmt.Sprintf("%s-%s.xlsx", province.Code, slugifyFilename(province.Name)),
		)

		finishedRange, err := runRange(regionCfg, scanRange{
			Code:       province.Code,
			Name:       province.Name,
			Start:      start,
			End:        end,
			PlannedEnd: end,
		})
		if err != nil {
			return fmt.Errorf("%s %s: %w", province.Code, province.Name, err)
		}
		ranges = append(ranges, finishedRange)
	}

	records, err := readCheckpoint(cfg.checkpoint)
	if err != nil {
		return err
	}
	if err := exportExcelForRanges(cfg, records, ranges); err != nil {
		return err
	}

	found, empty, failed := countStatusesInRanges(records, ranges)
	log.Printf("Tổng hợp tất cả vùng: có dữ liệu=%d, không có dữ liệu=%d, lỗi=%d", found, empty, failed)
	log.Printf("Đã tạo file tổng hợp %s", cfg.output)
	return nil
}

func runRange(cfg config, scan scanRange) (scanRange, error) {
	cfg.start = scan.Start
	cfg.end = scan.End
	if scan.PlannedEnd == 0 {
		scan.PlannedEnd = scan.End
	}
	if cfg.start > cfg.end {
		return scan, errors.New("start phải nhỏ hơn hoặc bằng end")
	}
	if cfg.workers < 1 || cfg.retries < 1 {
		return scan, errors.New("workers và retries phải lớn hơn 0")
	}
	if cfg.stopEmptyStreak < 0 {
		return scan, errors.New("stop-empty-streak phải lớn hơn hoặc bằng 0")
	}

	records, err := readCheckpoint(cfg.checkpoint)
	if err != nil {
		return scan, err
	}

	if stopAt, ok := findEmptyStreakStop(records, cfg.start, cfg.end, cfg.stopEmptyStreak); ok {
		cfg.end = stopAt
		scan.End = stopAt
		scan.StoppedEarly = true
		scan.StopReason = emptyStreakReason(cfg.stopEmptyStreak)
	}

	// Failed records are retried when the program is run again.
	done := make(map[int]bool, len(records))
	for sbd, record := range records {
		if sbd < cfg.start || sbd > cfg.end {
			continue
		}
		if record.Status == "found" || record.Status == "empty" {
			done[sbd] = true
		}
	}

	total := cfg.end - cfg.start + 1
	pending := total - len(done)
	log.Printf("%sPhạm vi: %s-%s (%d SBD), đã xong: %d, còn lại: %d",
		rangeLogPrefix(scan), cfg.formatSBD(cfg.start), cfg.formatSBD(cfg.end), total, len(done), pending)

	if pending > 0 {
		result, err := collect(cfg, records, done, pending)
		if err != nil {
			return scan, err
		}
		if result.StoppedEarly {
			cfg.end = result.ScannedEnd
			scan.End = result.ScannedEnd
			scan.StoppedEarly = true
			scan.StopReason = result.StopReason
		}
	}

	// Reload the flushed checkpoint as the single source of truth for export.
	records, err = readCheckpoint(cfg.checkpoint)
	if err != nil {
		return scan, err
	}
	if err := exportExcelForRanges(cfg, records, []scanRange{scan}); err != nil {
		return scan, err
	}

	found, empty, failed := countStatuses(records, cfg.start, cfg.end)
	if scan.StoppedEarly {
		log.Printf("%sDừng sớm tại %s: %s", rangeLogPrefix(scan), cfg.formatSBD(scan.End), scan.StopReason)
	}
	log.Printf("%sHoàn tất: có dữ liệu=%d, không có dữ liệu=%d, lỗi=%d", rangeLogPrefix(scan), found, empty, failed)
	log.Printf("Đã tạo %s", cfg.output)
	return scan, nil
}

func collect(cfg config, records map[int]checkpoint, done map[int]bool, pending int) (collectResult, error) {
	scanResult := collectResult{ScannedEnd: cfg.end}
	checkpointFile, err := os.OpenFile(cfg.checkpoint, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return scanResult, fmt.Errorf("mở checkpoint: %w", err)
	}
	defer checkpointFile.Close()
	writer := bufio.NewWriterSize(checkpointFile, 256*1024)
	defer writer.Flush()

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()

	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          cfg.workers * 2,
		MaxIdleConnsPerHost:   cfg.workers,
		MaxConnsPerHost:       cfg.workers,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: cfg.timeout,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: cfg.timeout}

	jobs := make(chan int, cfg.workers*2)
	results := make(chan checkpoint, cfg.workers*2)
	var wg sync.WaitGroup
	for i := 0; i < cfg.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sbd := range jobs {
				result := fetchWithRetry(ctx, client, cfg, sbd)
				select {
				case results <- result:
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for sbd := cfg.start; sbd <= cfg.end; sbd++ {
			if done[sbd] {
				continue
			}
			select {
			case jobs <- sbd:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	started := time.Now()
	var completed, found, failed atomic.Int64
	lastLog := time.Now()
	streakCursor := cfg.start
	emptyStreak := 0
	advanceEmptyStreak := func() {
		if cfg.stopEmptyStreak == 0 || scanResult.StoppedEarly {
			return
		}
		for streakCursor <= cfg.end {
			record, ok := records[streakCursor]
			if !ok {
				return
			}
			if record.Status == "empty" {
				emptyStreak++
				if emptyStreak >= cfg.stopEmptyStreak {
					scanResult.ScannedEnd = streakCursor
					scanResult.StoppedEarly = true
					scanResult.StopReason = emptyStreakReason(cfg.stopEmptyStreak)
					cancel()
					return
				}
			} else {
				emptyStreak = 0
			}
			streakCursor++
		}
	}

	for record := range results {
		line, marshalErr := json.Marshal(record)
		if marshalErr != nil {
			return scanResult, fmt.Errorf("mã hóa checkpoint: %w", marshalErr)
		}
		if _, err := writer.Write(append(line, '\n')); err != nil {
			return scanResult, fmt.Errorf("ghi checkpoint: %w", err)
		}
		records[record.SBD] = record
		advanceEmptyStreak()
		n := completed.Add(1)
		if record.Status == "found" {
			found.Add(1)
		} else if record.Status == "failed" {
			failed.Add(1)
		}

		if n%100 == 0 {
			if err := writer.Flush(); err != nil {
				return scanResult, fmt.Errorf("flush checkpoint: %w", err)
			}
		}
		if n%500 == 0 || time.Since(lastLog) >= 15*time.Second {
			rate := float64(n) / time.Since(started).Seconds()
			eta := time.Duration(float64(int64(pending)-n)/rate) * time.Second
			log.Printf("Tiến độ: %d/%d (%.1f%%), tìm thấy=%d, lỗi=%d, tốc độ=%.1f req/s, ETA=%s",
				n, pending, float64(n)*100/float64(pending), found.Load(), failed.Load(), rate, eta.Round(time.Second))
			lastLog = time.Now()
		}
	}
	if err := writer.Flush(); err != nil {
		return scanResult, fmt.Errorf("flush checkpoint: %w", err)
	}
	if err := checkpointFile.Sync(); err != nil {
		return scanResult, fmt.Errorf("sync checkpoint: %w", err)
	}
	if signalCtx.Err() != nil {
		return scanResult, fmt.Errorf("đã dừng; tiến độ đã được lưu vào %s", cfg.checkpoint)
	}
	return scanResult, nil
}

func fetchWithRetry(ctx context.Context, client *http.Client, cfg config, sbd int) checkpoint {
	var lastErr error
	for attempt := 1; attempt <= cfg.retries; attempt++ {
		item, found, retry, err := fetchOne(ctx, client, cfg, sbd)
		if err == nil {
			status := "empty"
			if found {
				status = "found"
			}
			return checkpoint{
				SBD:     sbd,
				Status:  status,
				Score:   item,
				Checked: time.Now().Format(time.RFC3339),
			}
		}
		lastErr = err
		if !retry || attempt == cfg.retries {
			break
		}

		delay := time.Duration(250*(1<<(attempt-1))) * time.Millisecond
		if delay > 8*time.Second {
			delay = 8 * time.Second
		}
		delay += time.Duration(rand.Intn(250)) * time.Millisecond
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			lastErr = ctx.Err()
			attempt = cfg.retries
		}
	}
	return checkpoint{
		SBD:     sbd,
		Status:  "failed",
		Error:   lastErr.Error(),
		Checked: time.Now().Format(time.RFC3339),
	}
}

func fetchOne(ctx context.Context, client *http.Client, cfg config, sbd int) (*score, bool, bool, error) {
	query := url.Values{}
	query.Set("sbd", cfg.formatSBD(sbd))
	query.Set("year", strconv.Itoa(cfg.year))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, false, false, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", cfg.userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, false, true, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, cfg.maxBodySize))
	if err != nil {
		return nil, false, true, err
	}
	if resp.StatusCode != http.StatusOK {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, false, retry, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload apiResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, false, true, fmt.Errorf("JSON không hợp lệ: %w", err)
	}
	if !payload.Success {
		return nil, false, true, errors.New("API trả success=false")
	}
	if payload.Total == 0 || len(payload.Data) == 0 {
		return nil, false, false, nil
	}
	item := payload.Data[0]
	item.SBD = normalizeSBD(item.SBD, sbd, cfg.sbdWidth)
	return &item, true, false, nil
}

func readCheckpoint(path string) (map[int]checkpoint, error) {
	records := make(map[int]checkpoint)
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return records, nil
	}
	if err != nil {
		return nil, fmt.Errorf("đọc checkpoint: %w", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		var record checkpoint
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return nil, fmt.Errorf("checkpoint dòng %d không hợp lệ: %w", lineNo, err)
		}
		records[record.SBD] = record
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("đọc checkpoint: %w", err)
	}
	return records, nil
}

func exportExcel(cfg config, records map[int]checkpoint) error {
	return exportExcelForRanges(cfg, records, []scanRange{{
		Start:      cfg.start,
		End:        cfg.end,
		PlannedEnd: cfg.end,
	}})
}

func exportExcelForRanges(cfg config, records map[int]checkpoint, ranges []scanRange) error {
	if len(ranges) == 0 {
		return errors.New("không có phạm vi để xuất Excel")
	}

	found, empty, failed := countStatusesInRanges(records, ranges)
	type scoreRow struct {
		item  score
		scan  scanRange
		order int
	}
	type failureRow struct {
		item checkpoint
		scan scanRange
	}
	scores := make([]scoreRow, 0, found)
	failures := make([]failureRow, 0, failed)
	for rangeIndex, scan := range ranges {
		for sbd := scan.Start; sbd <= scan.End; sbd++ {
			record, ok := records[sbd]
			if !ok {
				continue
			}
			if record.Status == "found" && record.Score != nil {
				item := *record.Score
				item.SBD = normalizeSBD(item.SBD, record.SBD, cfg.sbdWidth)
				scores = append(scores, scoreRow{item: item, scan: scan, order: rangeIndex})
			} else if record.Status == "failed" {
				failures = append(failures, failureRow{item: record, scan: scan})
			}
		}
	}
	sort.Slice(scores, func(i, j int) bool {
		if scores[i].item.SBD == scores[j].item.SBD {
			return scores[i].order < scores[j].order
		}
		return scores[i].item.SBD < scores[j].item.SBD
	})

	file := excelize.NewFile()
	defer file.Close()
	if err := file.SetSheetName("Sheet1", "KetQua"); err != nil {
		return err
	}

	includeRegionColumns := len(ranges) > 1
	headers := []string{
		"SỐ BÁO DANH", "TOÁN", "NGỮ VĂN", "VẬT LÝ", "HÓA HỌC", "SINH HỌC",
		"LỊCH SỬ", "ĐỊA LÝ", "KTPL", "TIN HỌC", "CÔNG NGHỆ CÔNG NGHIỆP",
		"CÔNG NGHỆ NÔNG NGHIỆP", "NGOẠI NGỮ", "MÔN NGOẠI NGỮ", "NGÀY SINH", "FILE",
	}
	if includeRegionColumns {
		headers = append([]string{"MÃ VÙNG", "VÙNG"}, headers...)
	}
	for column, header := range headers {
		cell, _ := excelize.CoordinatesToCellName(column+1, 1)
		_ = file.SetCellValue("KetQua", cell, header)
	}
	for i, row := range scores {
		item := row.item
		values := []any{
			item.SBD, numericOrText(item.Toan), numericOrText(item.Van), numericOrText(item.Ly),
			numericOrText(item.Hoa), numericOrText(item.Sinh), numericOrText(item.Su), numericOrText(item.Dia),
			numericOrText(item.KTPL), numericOrText(item.Tin), numericOrText(item.CNCN), numericOrText(item.CNNN),
			numericOrText(item.NgoaiNgu), item.MonNN, item.NgaySinh, item.FileName,
		}
		if includeRegionColumns {
			values = append([]any{row.scan.Code, row.scan.Name}, values...)
		}
		for column, value := range values {
			cell, _ := excelize.CoordinatesToCellName(column+1, i+2)
			_ = file.SetCellValue("KetQua", cell, value)
		}
	}

	headerStyle, err := file.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1F4E78"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border: []excelize.Border{
			{Type: "left", Color: "B7C9E2", Style: 1},
			{Type: "right", Color: "B7C9E2", Style: 1},
			{Type: "top", Color: "B7C9E2", Style: 1},
			{Type: "bottom", Color: "B7C9E2", Style: 1},
		},
	})
	if err != nil {
		return err
	}
	lastHeaderCell, _ := excelize.CoordinatesToCellName(len(headers), 1)
	lastColumnName, _ := excelize.ColumnNumberToName(len(headers))
	_ = file.SetCellStyle("KetQua", "A1", lastHeaderCell, headerStyle)
	_ = file.SetRowHeight("KetQua", 1, 38)
	if includeRegionColumns {
		_ = file.SetColWidth("KetQua", "A", "A", 10)
		_ = file.SetColWidth("KetQua", "B", "B", 32)
		_ = file.SetColWidth("KetQua", "C", "C", 15)
		_ = file.SetColWidth("KetQua", "D", "P", 13)
		_ = file.SetColWidth("KetQua", "Q", "R", 16)
	} else {
		_ = file.SetColWidth("KetQua", "A", "A", 15)
		_ = file.SetColWidth("KetQua", "B", "N", 13)
		_ = file.SetColWidth("KetQua", "O", "P", 16)
	}
	if len(scores) > 0 {
		_ = file.AutoFilter("KetQua", fmt.Sprintf("A1:%s%d", lastColumnName, len(scores)+1), nil)
		_ = file.SetPanes("KetQua", &excelize.Panes{
			Freeze: true, Split: false, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
		})
	}

	summaryIndex, err := file.NewSheet("TongHop")
	if err != nil {
		return err
	}
	summary := buildSummaryRows(cfg, ranges, found, empty, failed)
	for row, values := range summary {
		for column, value := range values {
			cell, _ := excelize.CoordinatesToCellName(column+1, row+1)
			_ = file.SetCellValue("TongHop", cell, value)
		}
	}
	_ = file.SetCellStyle("TongHop", "A1", "B1", headerStyle)
	_ = file.MergeCell("TongHop", "A1", "B1")
	_ = file.SetColWidth("TongHop", "A", "A", 30)
	_ = file.SetColWidth("TongHop", "B", "B", 24)

	if len(ranges) > 1 {
		tableStart := len(summary) + 2
		regionHeaders := []string{
			"MÃ VÙNG", "VÙNG", "SBD BẮT ĐẦU", "SBD KẾT THÚC ĐÃ QUÉT",
			"SBD KẾT THÚC KẾ HOẠCH", "CÓ DỮ LIỆU", "KHÔNG CÓ DỮ LIỆU", "LỖI", "DỪNG SỚM",
		}
		for column, header := range regionHeaders {
			cell, _ := excelize.CoordinatesToCellName(column+1, tableStart)
			_ = file.SetCellValue("TongHop", cell, header)
		}
		lastRegionHeader, _ := excelize.CoordinatesToCellName(len(regionHeaders), tableStart)
		_ = file.SetCellStyle("TongHop", fmt.Sprintf("A%d", tableStart), lastRegionHeader, headerStyle)
		for i, scan := range ranges {
			rangeFound, rangeEmpty, rangeFailed := countStatuses(records, scan.Start, scan.End)
			stopValue := "Không"
			if scan.StoppedEarly {
				stopValue = scan.StopReason
			}
			values := []any{
				scan.Code, scan.Name, cfg.formatSBD(scan.Start), cfg.formatSBD(scan.End),
				cfg.formatSBD(scan.PlannedEnd), rangeFound, rangeEmpty, rangeFailed, stopValue,
			}
			for column, value := range values {
				cell, _ := excelize.CoordinatesToCellName(column+1, tableStart+i+1)
				_ = file.SetCellValue("TongHop", cell, value)
			}
		}
		_ = file.SetColWidth("TongHop", "C", "E", 19)
		_ = file.SetColWidth("TongHop", "F", "I", 18)
	}

	if len(failures) > 0 {
		if _, err := file.NewSheet("Loi"); err != nil {
			return err
		}
		failureHeaders := []string{"SỐ BÁO DANH", "LỖI", "THỜI ĐIỂM"}
		if includeRegionColumns {
			failureHeaders = append([]string{"MÃ VÙNG", "VÙNG"}, failureHeaders...)
		}
		for i, header := range failureHeaders {
			cell, _ := excelize.CoordinatesToCellName(i+1, 1)
			_ = file.SetCellValue("Loi", cell, header)
		}
		for i, failure := range failures {
			values := []any{cfg.formatSBD(failure.item.SBD), failure.item.Error, failure.item.Checked}
			if includeRegionColumns {
				values = append([]any{failure.scan.Code, failure.scan.Name}, values...)
			}
			for column, value := range values {
				cell, _ := excelize.CoordinatesToCellName(column+1, i+2)
				_ = file.SetCellValue("Loi", cell, value)
			}
		}
		lastFailureHeader, _ := excelize.CoordinatesToCellName(len(failureHeaders), 1)
		_ = file.SetCellStyle("Loi", "A1", lastFailureHeader, headerStyle)
		if includeRegionColumns {
			_ = file.SetColWidth("Loi", "A", "A", 10)
			_ = file.SetColWidth("Loi", "B", "B", 32)
			_ = file.SetColWidth("Loi", "C", "C", 15)
			_ = file.SetColWidth("Loi", "D", "D", 70)
			_ = file.SetColWidth("Loi", "E", "E", 25)
		} else {
			_ = file.SetColWidth("Loi", "A", "A", 15)
			_ = file.SetColWidth("Loi", "B", "B", 70)
			_ = file.SetColWidth("Loi", "C", "C", 25)
		}
	}

	file.SetActiveSheet(summaryIndex)
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(cfg.output)), 0o755); err != nil && filepath.Dir(filepath.Clean(cfg.output)) != "." {
		return fmt.Errorf("tạo thư mục đầu ra: %w", err)
	}
	if err := file.SaveAs(cfg.output); err != nil {
		return fmt.Errorf("ghi Excel: %w", err)
	}
	return nil
}

func regionBounds(code string, limit int) (int, int, error) {
	if !isDigits(code) {
		return 0, 0, fmt.Errorf("mã vùng không hợp lệ: %s", code)
	}
	codeNumber, err := strconv.Atoi(code)
	if err != nil {
		return 0, 0, fmt.Errorf("mã vùng không hợp lệ: %w", err)
	}
	start := codeNumber*1000000 + 1
	return start, start + limit - 1, nil
}

func defaultRegionOutputDir(output string) string {
	clean := filepath.Clean(output)
	extension := filepath.Ext(clean)
	base := strings.TrimSuffix(filepath.Base(clean), extension)
	if base == "" || base == "." {
		base = "diem-thi"
	}
	name := base + "-theo-vung"
	if dir := filepath.Dir(clean); dir != "." {
		return filepath.Join(dir, name)
	}
	return name
}

func rangeLogPrefix(scan scanRange) string {
	if scan.Code == "" && scan.Name == "" {
		return ""
	}
	if scan.Name == "" {
		return fmt.Sprintf("[%s] ", scan.Code)
	}
	return fmt.Sprintf("[%s %s] ", scan.Code, scan.Name)
}

func emptyStreakReason(threshold int) string {
	return fmt.Sprintf("%d SBD liên tiếp không có dữ liệu", threshold)
}

func findEmptyStreakStop(records map[int]checkpoint, start, end, threshold int) (int, bool) {
	if threshold <= 0 {
		return 0, false
	}
	emptyStreak := 0
	for sbd := start; sbd <= end; sbd++ {
		record, ok := records[sbd]
		if !ok {
			return 0, false
		}
		if record.Status == "empty" {
			emptyStreak++
			if emptyStreak >= threshold {
				return sbd, true
			}
			continue
		}
		emptyStreak = 0
	}
	return 0, false
}

func buildSummaryRows(cfg config, ranges []scanRange, found, empty, failed int) [][]any {
	if len(ranges) == 1 {
		scan := ranges[0]
		rows := [][]any{
			{"THỐNG KÊ QUÉT ĐIỂM THI"},
			{"Thời điểm xuất", time.Now().Format("02/01/2006 15:04:05")},
			{"Năm thi", cfg.year},
			{"SBD bắt đầu", cfg.formatSBD(scan.Start)},
			{"SBD kết thúc", cfg.formatSBD(scan.End)},
			{"Tổng SBD trong phạm vi", rangeSize(scan.Start, scan.End)},
			{"Có dữ liệu", found},
			{"Không có dữ liệu", empty},
			{"Lỗi sau retry", failed},
		}
		if scan.Code != "" {
			rows = append(rows,
				[]any{"Mã vùng", scan.Code},
				[]any{"Vùng", scan.Name},
			)
		}
		if scan.PlannedEnd != 0 && scan.PlannedEnd != scan.End {
			rows = append(rows, []any{"SBD kết thúc kế hoạch", cfg.formatSBD(scan.PlannedEnd)})
		}
		if scan.StoppedEarly {
			rows = append(rows, []any{"Dừng sớm", scan.StopReason})
		}
		return rows
	}

	return [][]any{
		{"THỐNG KÊ QUÉT ĐIỂM THI"},
		{"Thời điểm xuất", time.Now().Format("02/01/2006 15:04:05")},
		{"Năm thi", cfg.year},
		{"Số vùng", len(ranges)},
		{"Tổng SBD đã quét", scannedTotal(ranges)},
		{"Tổng SBD tối đa theo kế hoạch", plannedTotal(ranges)},
		{"Có dữ liệu", found},
		{"Không có dữ liệu", empty},
		{"Lỗi sau retry", failed},
	}
}

func scannedTotal(ranges []scanRange) int {
	total := 0
	for _, scan := range ranges {
		total += rangeSize(scan.Start, scan.End)
	}
	return total
}

func plannedTotal(ranges []scanRange) int {
	total := 0
	for _, scan := range ranges {
		plannedEnd := scan.PlannedEnd
		if plannedEnd == 0 {
			plannedEnd = scan.End
		}
		total += rangeSize(scan.Start, plannedEnd)
	}
	return total
}

func rangeSize(start, end int) int {
	if end < start {
		return 0
	}
	return end - start + 1
}

func slugifyFilename(value string) string {
	normalized := removeVietnameseMarks(strings.ToLower(value))
	var builder strings.Builder
	lastDash := true
	for _, char := range normalized {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			builder.WriteRune(char)
			lastDash = false
			continue
		}
		if !lastDash {
			builder.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(builder.String(), "-")
	if slug == "" {
		return "vung"
	}
	return slug
}

func removeVietnameseMarks(value string) string {
	replacer := strings.NewReplacer(
		"à", "a", "á", "a", "ạ", "a", "ả", "a", "ã", "a",
		"â", "a", "ầ", "a", "ấ", "a", "ậ", "a", "ẩ", "a", "ẫ", "a",
		"ă", "a", "ằ", "a", "ắ", "a", "ặ", "a", "ẳ", "a", "ẵ", "a",
		"è", "e", "é", "e", "ẹ", "e", "ẻ", "e", "ẽ", "e",
		"ê", "e", "ề", "e", "ế", "e", "ệ", "e", "ể", "e", "ễ", "e",
		"ì", "i", "í", "i", "ị", "i", "ỉ", "i", "ĩ", "i",
		"ò", "o", "ó", "o", "ọ", "o", "ỏ", "o", "õ", "o",
		"ô", "o", "ồ", "o", "ố", "o", "ộ", "o", "ổ", "o", "ỗ", "o",
		"ơ", "o", "ờ", "o", "ớ", "o", "ợ", "o", "ở", "o", "ỡ", "o",
		"ù", "u", "ú", "u", "ụ", "u", "ủ", "u", "ũ", "u",
		"ư", "u", "ừ", "u", "ứ", "u", "ự", "u", "ử", "u", "ữ", "u",
		"ỳ", "y", "ý", "y", "ỵ", "y", "ỷ", "y", "ỹ", "y",
		"đ", "d",
	)
	return replacer.Replace(value)
}

func countStatuses(records map[int]checkpoint, start, end int) (found, empty, failed int) {
	for sbd := start; sbd <= end; sbd++ {
		record, ok := records[sbd]
		if !ok {
			failed++
			continue
		}
		switch record.Status {
		case "found":
			found++
		case "empty":
			empty++
		default:
			failed++
		}
	}
	return
}

func countStatusesInRanges(records map[int]checkpoint, ranges []scanRange) (found, empty, failed int) {
	for _, scan := range ranges {
		rangeFound, rangeEmpty, rangeFailed := countStatuses(records, scan.Start, scan.End)
		found += rangeFound
		empty += rangeEmpty
		failed += rangeFailed
	}
	return
}

func numericOrText(value string) any {
	if value == "" {
		return ""
	}
	number, err := strconv.ParseFloat(strings.ReplaceAll(value, ",", "."), 64)
	if err != nil {
		return value
	}
	return number
}
