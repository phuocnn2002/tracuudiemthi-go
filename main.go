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
	endpoint        = "https://s6.tuoitre.vn/api/diem-thi-thpt.htm"
	defaultStartSBD = 24000001
	defaultEndSBD   = 24044060
	defaultSBDWidth = 8
)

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
	start       int
	end         int
	sbdWidth    int
	year        int
	workers     int
	retries     int
	timeout     time.Duration
	checkpoint  string
	output      string
	userAgent   string
	maxBodySize int64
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
	if cfg.start > cfg.end {
		return errors.New("start phải nhỏ hơn hoặc bằng end")
	}
	if cfg.workers < 1 || cfg.retries < 1 {
		return errors.New("workers và retries phải lớn hơn 0")
	}

	records, err := readCheckpoint(cfg.checkpoint)
	if err != nil {
		return err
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
	log.Printf("Phạm vi: %s-%s (%d SBD), đã xong: %d, còn lại: %d", cfg.formatSBD(cfg.start), cfg.formatSBD(cfg.end), total, len(done), pending)

	if pending > 0 {
		if err := collect(cfg, records, done, pending); err != nil {
			return err
		}
	}

	// Reload the flushed checkpoint as the single source of truth for export.
	records, err = readCheckpoint(cfg.checkpoint)
	if err != nil {
		return err
	}
	if err := exportExcel(cfg, records); err != nil {
		return err
	}

	found, empty, failed := countStatuses(records, cfg.start, cfg.end)
	log.Printf("Hoàn tất: có dữ liệu=%d, không có dữ liệu=%d, lỗi=%d", found, empty, failed)
	log.Printf("Đã tạo %s", cfg.output)
	return nil
}

func collect(cfg config, records map[int]checkpoint, done map[int]bool, pending int) error {
	checkpointFile, err := os.OpenFile(cfg.checkpoint, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("mở checkpoint: %w", err)
	}
	defer checkpointFile.Close()
	writer := bufio.NewWriterSize(checkpointFile, 256*1024)
	defer writer.Flush()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
	for result := range results {
		line, marshalErr := json.Marshal(result)
		if marshalErr != nil {
			return fmt.Errorf("mã hóa checkpoint: %w", marshalErr)
		}
		if _, err := writer.Write(append(line, '\n')); err != nil {
			return fmt.Errorf("ghi checkpoint: %w", err)
		}
		records[result.SBD] = result
		n := completed.Add(1)
		if result.Status == "found" {
			found.Add(1)
		} else if result.Status == "failed" {
			failed.Add(1)
		}

		if n%100 == 0 {
			if err := writer.Flush(); err != nil {
				return fmt.Errorf("flush checkpoint: %w", err)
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
		return fmt.Errorf("flush checkpoint: %w", err)
	}
	if err := checkpointFile.Sync(); err != nil {
		return fmt.Errorf("sync checkpoint: %w", err)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("đã dừng; tiến độ đã được lưu vào %s", cfg.checkpoint)
	}
	return nil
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
	found, empty, failed := countStatuses(records, cfg.start, cfg.end)
	scores := make([]score, 0, found)
	failures := make([]checkpoint, 0, failed)
	for sbd := cfg.start; sbd <= cfg.end; sbd++ {
		record, ok := records[sbd]
		if !ok {
			continue
		}
		if record.Status == "found" && record.Score != nil {
			item := *record.Score
			item.SBD = normalizeSBD(item.SBD, record.SBD, cfg.sbdWidth)
			scores = append(scores, item)
		} else if record.Status == "failed" {
			failures = append(failures, record)
		}
	}
	sort.Slice(scores, func(i, j int) bool { return scores[i].SBD < scores[j].SBD })

	file := excelize.NewFile()
	defer file.Close()
	if err := file.SetSheetName("Sheet1", "KetQua"); err != nil {
		return err
	}

	headers := []string{
		"SỐ BÁO DANH", "TOÁN", "NGỮ VĂN", "VẬT LÝ", "HÓA HỌC", "SINH HỌC",
		"LỊCH SỬ", "ĐỊA LÝ", "KTPL", "TIN HỌC", "CÔNG NGHỆ CÔNG NGHIỆP",
		"CÔNG NGHỆ NÔNG NGHIỆP", "NGOẠI NGỮ", "MÔN NGOẠI NGỮ", "NGÀY SINH", "FILE",
	}
	for column, header := range headers {
		cell, _ := excelize.CoordinatesToCellName(column+1, 1)
		_ = file.SetCellValue("KetQua", cell, header)
	}
	for i, item := range scores {
		values := []any{
			item.SBD, numericOrText(item.Toan), numericOrText(item.Van), numericOrText(item.Ly),
			numericOrText(item.Hoa), numericOrText(item.Sinh), numericOrText(item.Su), numericOrText(item.Dia),
			numericOrText(item.KTPL), numericOrText(item.Tin), numericOrText(item.CNCN), numericOrText(item.CNNN),
			numericOrText(item.NgoaiNgu), item.MonNN, item.NgaySinh, item.FileName,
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
	_ = file.SetCellStyle("KetQua", "A1", "P1", headerStyle)
	_ = file.SetRowHeight("KetQua", 1, 38)
	_ = file.SetColWidth("KetQua", "A", "A", 15)
	_ = file.SetColWidth("KetQua", "B", "N", 13)
	_ = file.SetColWidth("KetQua", "O", "P", 16)
	if len(scores) > 0 {
		_ = file.AutoFilter("KetQua", fmt.Sprintf("A1:P%d", len(scores)+1), nil)
		_ = file.SetPanes("KetQua", &excelize.Panes{
			Freeze: true, Split: false, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft",
		})
	}

	summaryIndex, err := file.NewSheet("TongHop")
	if err != nil {
		return err
	}
	summary := [][]any{
		{"THỐNG KÊ QUÉT ĐIỂM THI"},
		{"Thời điểm xuất", time.Now().Format("02/01/2006 15:04:05")},
		{"Năm thi", cfg.year},
		{"SBD bắt đầu", cfg.formatSBD(cfg.start)},
		{"SBD kết thúc", cfg.formatSBD(cfg.end)},
		{"Tổng SBD trong phạm vi", cfg.end - cfg.start + 1},
		{"Có dữ liệu", found},
		{"Không có dữ liệu", empty},
		{"Lỗi sau retry", failed},
	}
	for row, values := range summary {
		for column, value := range values {
			cell, _ := excelize.CoordinatesToCellName(column+1, row+1)
			_ = file.SetCellValue("TongHop", cell, value)
		}
	}
	_ = file.SetCellStyle("TongHop", "A1", "B1", headerStyle)
	_ = file.MergeCell("TongHop", "A1", "B1")
	_ = file.SetColWidth("TongHop", "A", "A", 28)
	_ = file.SetColWidth("TongHop", "B", "B", 22)

	if len(failures) > 0 {
		if _, err := file.NewSheet("Loi"); err != nil {
			return err
		}
		for i, header := range []string{"SỐ BÁO DANH", "LỖI", "THỜI ĐIỂM"} {
			cell, _ := excelize.CoordinatesToCellName(i+1, 1)
			_ = file.SetCellValue("Loi", cell, header)
		}
		for i, failure := range failures {
			_ = file.SetCellValue("Loi", fmt.Sprintf("A%d", i+2), cfg.formatSBD(failure.SBD))
			_ = file.SetCellValue("Loi", fmt.Sprintf("B%d", i+2), failure.Error)
			_ = file.SetCellValue("Loi", fmt.Sprintf("C%d", i+2), failure.Checked)
		}
		_ = file.SetCellStyle("Loi", "A1", "C1", headerStyle)
		_ = file.SetColWidth("Loi", "A", "A", 15)
		_ = file.SetColWidth("Loi", "B", "B", 70)
		_ = file.SetColWidth("Loi", "C", "C", 25)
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
