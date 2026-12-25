# FlyPlay — Phân tích, phản biện và kế hoạch triển khai

Tài liệu này ghi lại (1) hiện trạng repository lúc bắt đầu, (2) phản biện các
quyết định kỹ thuật trong đề bài, (3) kế hoạch theo phase và trạng thái thực tế.

## 1. Hiện trạng lúc bắt đầu

| Hạng mục | Kết quả kiểm tra |
|---|---|
| Mã nguồn có sẵn | Không có. Workspace trống → dự án tạo mới hoàn toàn trong `flyplay/`. |
| FlyUI | Không có package, mã nguồn hay tài liệu → **không dùng**, không giả định component nào (ADR 0002). |
| IRON SECTOR '84 | Không có mã nguồn → viết game mẫu gốc *Gridline Bastion* (ADR 0010). |
| Công cụ | Go, Node.js (chỉ để test), Chromium + Playwright, Docker. |
| Dự án khác | Không có; không đụng tới gì ngoài `flyplay/`. |

## 2. Phản biện đề bài

### 2.1 Những điểm đồng ý và giữ nguyên

| Quyết định | Nhận xét |
|---|---|
| Go + một binary | Đúng cho người dùng tự host: một file, không runtime, cross-compile dễ. |
| SQLite thay vì DB ngoài | Đúng. Dữ liệu có quan hệ rõ (game–phiên bản–phiên chơi–save–lời mời), cần truy vấn/sắp xếp. bbolt sẽ buộc tự viết chỉ mục (ADR 0003). |
| HTML + HTMX + vanilla JS | Phù hợp: launcher chủ yếu là trang và form. Phần tương tác thật sự (player, import, controller) vẫn phải viết JS thuần — HTMX không giúp gì ở đó. |
| iframe cách ly + SDK qua postMessage | Đúng hướng. Chi tiết quan trọng nằm ở mục 2.2. |
| Không Node.js ở production | Giữ. Node.js chỉ dùng cho test SDK và Playwright. |

### 2.2 Những điểm đề bài nói chưa đủ hoặc tự mâu thuẫn

**(a) "Origin riêng" + "chạy trên localhost/NAS" + "offline".**
Cách ly mạnh nhất là mỗi game một subdomain, nhưng cần wildcard DNS/TLS — không khả thi với `localhost` hay IP LAN. Chỉ khác cổng thì cookie **không** được cách ly theo cổng. Lời giải đã chọn (ADR 0004): cổng/host thứ hai **và** `sandbox` không có `allow-same-origin` → origin "opaque": game không có cookie, không có storage chung, không đụng được DOM cha — bất kể cấu hình host. Quyền đọc file game là một *play token* ngẫu nhiên trong URL, không phải cookie.

**(b) Hệ quả của origin opaque mà đề bài yêu cầu "phân tích".**
Đã đo bằng trình duyệt thật (E2E bước 6): ES modules, `fetch`, `import()` động, WebAssembly, ảnh, blob worker **chạy được** nếu máy chủ game trả `Access-Control-Allow-Origin: *` (an toàn vì không có cookie, token mới là khóa). `localStorage`/cookie **ném lỗi** → phải có lớp giả lập cho game không dùng SDK (ADR 0007). IndexedDB, service worker, `new Worker('file.js')` **không chạy** — nêu rõ trong tài liệu, chưa giải quyết ở V1.

**(c) "Chặn mạng mặc định" đối đầu với "game AI sinh ra hay dùng CDN".**
CSP chặn mọi host ngoài. Khi import, FlyPlay liệt kê các host mà package tham chiếu; chủ máy hoặc đóng gói lại file, hoặc bật *Allow external network* cho riêng game đó. Đây là công tắc bật/tắt (thêm `https:`), chưa phải allow-list theo host — đưa vào V1.1. Cần nói thẳng: khi bật, game có thể gửi dữ liệu của chính nó ra ngoài.

**(d) "Không truyền token vào game" đối đầu với "game gọi REST".**
Nếu game tự gọi REST thì phải có token trong mã không tin cậy. Vì vậy game **không** gọi REST: SDK chỉ nói chuyện với trang launcher qua `MessagePort`; launcher kiểm tra, giới hạn tần suất rồi mới gọi máy chủ bằng phiên của chính nó; máy chủ kiểm tra lại và tự suy ra game + người chơi từ phiên chơi (ADR 0006).

**(e) "Đo thời gian chơi thật".**
Không thể tin game tự báo. Launcher gửi heartbeat 10 giây kèm cờ *active*; máy chủ cộng tối đa 20 giây mỗi nhịp (laptop ngủ không bị tính), không cộng khi tạm dừng/ẩn tab; phiên mất heartbeat 10 phút được đóng tại nhịp cuối.

**(f) Lời mời và NAT.**
Đề bài yêu cầu "giải thích". Lời mời chỉ kiểm soát quyền truy cập *máy chủ*: bạn bè ngoài mạng nhà không vào được nếu chủ máy không dùng VPN hoặc reverse proxy; và mọi file đã gửi tới trình duyệt khách đều có thể bị sao chép. Cả hai được ghi trong README, SECURITY và ngay trên trang Invitations.

**(g) "Repository layer", "REST" như một danh sách kỹ thuật.**
Với ~15 bảng và một engine DB, tầng repository chỉ là mã chuyển tiếp → bỏ (ADR 0005). "REST" được hiểu là: trang server-render + một JSON API nhỏ cho những chỗ không thể là form; không dựng một public REST API đầy đủ mà V1 không có client nào dùng.

**(h) Thiết lập chủ máy "an toàn, không mật khẩu mặc định" khi bind LAN/Docker.**
Nếu ai trong mạng cũng mở được `/setup` trước chủ máy thì họ chiếm máy. Giải pháp: chỉ kết nối loopback trực tiếp (kèm Host loopback, chống DNS rebinding) mới được setup không cần mã; mọi trường hợp khác phải nhập *setup code* in ra console.

**(i) Gamepad.**
Trong iframe sandbox khác origin, Gamepad API cần permission policy và hành vi khác nhau giữa trình duyệt. Launcher đọc tay cầm và gửi *semantic actions* cho game; SDK trộn với bàn phím. Giới hạn trung thực: không có tay cầm thật trong môi trường build — chỉ kiểm thử bằng tay cầm giả lập.

**(j) Phạm vi.**
Đề bài rất rộng cho một bản V1. Thứ tự ưu tiên khi phải chọn: an toàn dữ liệu và cách ly > luồng nhập–chơi–lưu > lời mời > tiện ích. Không có mục nào trong phạm vi V1 bị bỏ; những gì chưa làm đều là thứ đề bài tự xếp ra ngoài (MCP) hoặc là nâng cấp tiện nghi (xem ROADMAP).

### 2.3 Thay đổi so với đề bài (tóm tắt)

| Đề bài | Thực tế | Lý do |
|---|---|---|
| FlyUI | Design system CSS tự viết | FlyUI không có trong repo |
| IRON SECTOR '84 | Game mẫu gốc Gridline Bastion | Không có mã nguồn |
| Repository layer | Service chứa SQL | Tránh tầng thừa |
| Game gọi REST | Game → launcher (MessagePort) → REST | Không đưa token vào game |
| "Origin riêng" | Origin riêng + origin opaque + token URL | Cookie không cách ly theo cổng |
| Guest session | Hết hạn cùng lời mời | Một công tắc thu hồi duy nhất |
| Argon2/bcrypt (ngầm định) | PBKDF2-SHA256 600k (stdlib) | Không thêm dependency |

## 3. Kế hoạch theo phase và trạng thái

| Phase | Nội dung | Trạng thái | Kiểm chứng |
|---|---|---|---|
| 0 | Phân tích repo, phản biện, kiến trúc, mô hình dữ liệu | Xong | Tài liệu này, `docs/ARCHITECTURE.md`, ADR |
| 1 | Nền tảng: cấu hình, SQLite + migration, auth chủ máy, CSRF, hai listener, health, shutdown | Xong | `TestMigrationAndReopen`, `TestSetupOnlyOnceAndLogin`, `TestFirstRunSetupGate`, `TestCSRFAndCrossOrigin` |
| 2 | Định dạng game, validator, import (staging, atomic, rollback, trùng lặp, cập nhật, export) | Xong | `TestImportVariants`, `TestRejectUnsafePackages`, `TestManifestValidation`, E2E 2 |
| 3 | Runtime cách ly: máy chủ game, token, CSP/sandbox, Compatibility Mode | Xong | `TestGameOrigin`, `TestGameFileAccess`, E2E 5–7 |
| 4 | SDK + cầu nối launcher: handshake, điểm, save, thành tích, pause, audio | Xong | 17 test SDK, `TestScoreSaveAchievements`, E2E 3–4 |
| 5 | Phiên chơi, thời gian chơi, save nhiều slot/backup/schema version, lịch sử | Xong | `TestPlaySessionLifecycle`, `TestUpdateKeepsSavesAndFlagsSchemaChange`, E2E 8 |
| 6 | Giao diện console: thư viện, chi tiết game, tìm kiếm, bộ sưu tập, responsive, điều hướng bàn phím/tay cầm | Xong | E2E 14, 15, 17, 18 |
| 7 | Tay cầm: màn hình thử, vùng chết, mapping theo game, semantic actions | Xong (tay cầm giả lập) | Test SDK input, E2E 14 |
| 8 | Lời mời và khách: mã băm HMAC, đổi mã nguyên tử, rate limit, thu hồi, cách ly | Xong | `TestInvitationsAndIsolation`, `TestGuestCannotReachOwnerSurface`, E2E 9–12 |
| 9 | Lưu trữ, sao lưu, khôi phục | Xong | `TestBackupRestoreRoundTrip`, `TestStorageOrphans`, E2E 13 |
| 10 | Developer & SDK: tài liệu, template, schema, validator, AI prompt | Xong | E2E 16 |
| 11 | Game mẫu + fixtures (HTML đơn, đa asset, SDK, lỗi, thù địch) | Xong | E2E 2, 6, 7 |
| 12 | Triển khai: Dockerfile non-root, compose, build đa nền tảng, README | Xong | Image build + chạy + healthcheck + restart giữ dữ liệu |
| 13 | Rà soát bảo mật, tài liệu, báo cáo | Xong | `docs/SECURITY.md`, `docs/TEST-PLAN.md` |

## 4. Giả định đã dùng

1. Một chủ máy duy nhất; các "player profile" là danh tính cục bộ để tách tiến trình, không phải tài khoản.
2. Trình duyệt hiện đại (Chromium/Firefox/Safari bản hiện hành); không hỗ trợ trình duyệt cũ.
3. Ngôn ngữ giao diện V1 là tiếng Anh.
4. Thư viện cỡ cá nhân: hàng chục đến vài trăm game.
5. Người có quyền đọc thư mục dữ liệu trên máy chủ nằm ngoài mô hình đe dọa.

## 5. Việc còn lại sau V1

Xem `docs/ROADMAP.md` và mục "What is not covered" trong `docs/TEST-PLAN.md`.

## Bổ sung 1.1.0 (FlyPlay)

Theo yêu cầu của chủ dự án: đổi tên thành FlyPlay, áp dụng giao diện từ bản
phác thảo (tối, kiểu game store, top nav, Settings dạng tab ngang) và thêm
quản lý tài khoản (email + mật khẩu, Google tùy chọn). Ba điểm chưa được chủ
dự án trả lời nên chọn phương án thận trọng, ghi tại
[ADR 0012](docs/decisions/0012-accounts-and-google-sign-in.md): đăng ký mặc
định tắt; Google chỉ bật khi có Client ID riêng; không gửi email. Trạng thái:
xong, đã kiểm thử tự động; đăng nhập Google thật chưa thử.
