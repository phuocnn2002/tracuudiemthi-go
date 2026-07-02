# Thu thập điểm thi THPT

Chương trình gọi API Tuổi Trẻ cho một dải số báo danh, tự retry khi gặp lỗi tạm
thời, lưu checkpoint và xuất kết quả sang Excel.

```bash
go run . \
  -start 24000001 \
  -end 24044060 \
  -year 2026 \
  -workers 12 \
  -retries 7 \
  -output diem-thi-2026.xlsx
```

SBD có số `0` ở đầu cũng nhập trực tiếp được, ví dụ:

```bash
go run . \
  -start 01000001 \
  -end 01129173 \
  -year 2026 \
  -workers 12 \
  -retries 7 \
  -output diem-thi-hanoi-2026.xlsx
```

Nếu chương trình bị dừng, chạy lại cùng lệnh để tiếp tục từ
`diemthi-checkpoint.jsonl`. Các SBD lỗi sẽ được thử lại.

Xem tất cả tùy chọn:

```bash
go run . -help
```
