# Thu thập điểm thi THPT

Chương trình gọi API Tuổi Trẻ cho một dải số báo danh, tự retry khi gặp lỗi tạm
thời, lưu checkpoint và xuất kết quả sang Excel.

Quét toàn bộ 35 mã vùng, mỗi vùng tối đa 200000 SBD, tự dừng sớm nếu gặp
10000 SBD liên tiếp không có dữ liệu:

```bash
go run . \
  -all-regions \
  -year 2026 \
  -workers 12 \
  -retries 7 \
  -region-limit 200000 \
  -stop-empty-streak 10000 \
  -output diem-thi-2026.xlsx
```

Lệnh này tạo file tổng hợp `diem-thi-2026.xlsx` và các file từng vùng trong thư
mục `diem-thi-2026-theo-vung/`. Ví dụ Hà Nội sẽ quét từ `01000001` đến tối đa
`01200000`, nhưng sẽ ngắt sớm khi đã gặp đủ chuỗi SBD trống theo cấu hình.

Quét một dải SBD thủ công:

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
