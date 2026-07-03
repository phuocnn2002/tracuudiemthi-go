//go:build verify

package main

import (
	"strconv"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestGeneratedWorkbook(t *testing.T) {
	const workbook = "diem-thi-2026.xlsx"

	file, err := excelize.OpenFile(workbook)
	if err != nil {
		t.Fatalf("không mở được %s: %v", workbook, err)
	}
	defer file.Close()

	sheets := file.GetSheetList()
	if len(sheets) != 2 || sheets[0] != "KetQua" || sheets[1] != "TongHop" {
		t.Fatalf("danh sách sheet không đúng: %v", sheets)
	}

	rows, err := file.GetRows("KetQua")
	if err != nil {
		t.Fatalf("không đọc được sheet KetQua: %v", err)
	}
	if got, want := len(rows), 43813; got != want {
		t.Fatalf("số dòng KetQua = %d, muốn %d (gồm header)", got, want)
	}
	if got, want := len(rows[0]), 16; got != want {
		t.Fatalf("số cột = %d, muốn %d", got, want)
	}
	if rows[0][0] != "SỐ BÁO DANH" {
		t.Fatalf("header đầu tiên không đúng: %q", rows[0][0])
	}

	found, err := file.GetCellValue("TongHop", "B7")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := file.GetCellValue("TongHop", "B8")
	if err != nil {
		t.Fatal(err)
	}
	failed, err := file.GetCellValue("TongHop", "B9")
	if err != nil {
		t.Fatal(err)
	}
	if found != strconv.Itoa(43812) || empty != strconv.Itoa(248) || failed != "0" {
		t.Fatalf("thống kê không đúng: found=%s empty=%s failed=%s", found, empty, failed)
	}

	lastSBD, err := file.GetCellValue("KetQua", "A43813")
	if err != nil {
		t.Fatal(err)
	}
	if lastSBD != "24044060" {
		t.Fatalf("SBD cuối không đúng: %s", lastSBD)
	}
}
