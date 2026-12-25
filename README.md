# FlyArcade

**Máy chơi game cá nhân tự host.** Bạn đưa các game HTML do mình tạo (hoặc tạo
bằng AI) vào máy của mình, rồi chơi trên trình duyệt bằng bàn phím hoặc tay cầm.
Không tài khoản đám mây, không quảng cáo, không cần Internet sau khi cài.

*Your games, your server, your progress.*

- Thư viện game với "Continue playing", tìm kiếm, yêu thích, bộ sưu tập
- Nhập game từ một file HTML hoặc ZIP — có kiểm tra, không bao giờ chạy mã trên máy chủ
- Mỗi game chạy trong khung cách ly: không đọc được thư viện, dữ liệu game khác hay phiên đăng nhập của bạn
- Lưu điểm, save, thành tích, thời gian chơi theo từng người chơi
- Điều khiển bằng tay cầm (cả giao diện lẫn trong game)
- Mời bạn bè chơi **một** game bằng mã có hạn, thu hồi được ngay
- Sao lưu và khôi phục toàn bộ bằng một file
- SDK nhỏ + mẫu prompt để AI viết game tương thích

Giao diện và tài liệu kỹ thuật bằng tiếng Anh. Tài liệu chi tiết nằm trong [`docs/`](docs/).

---

## Cài đặt nhanh

### Cách 1 — File chạy (Windows / Linux / macOS)

1. Lấy file phù hợp trong `dist/` (tự build bằng `sh scripts/build.sh`, cần Go 1.26+):
   `flyarcade-1.0.0-windows-amd64.exe`, `…-linux-amd64`, `…-linux-arm64` (Raspberry Pi 4/5, NAS ARM), `…-darwin-arm64`.
2. Đặt file vào một thư mục riêng và chạy nó (Windows: nhấp đúp; Linux/macOS: `./flyarcade-…`).
3. Mở trình duyệt tại **http://localhost:8484** và tạo mật khẩu chủ máy.

Dữ liệu nằm trong thư mục `data/` cạnh file chạy. Dừng bằng `Ctrl+C`.

### Cách 2 — Docker

```sh
docker compose up -d
docker compose logs flyarcade     # xem "Setup code" cho lần chạy đầu
```

Mở **http://localhost:8484**. Vì trình duyệt kết nối vào container từ bên ngoài,
lần đầu bạn cần nhập *Setup code* in trong log. Dữ liệu nằm trong volume
`flyarcade-data`. Container chạy bằng user không phải root, hệ thống file chỉ đọc.

### Thử ngay với game mẫu

```sh
sh scripts/build-examples.sh      # tạo dist/examples/*.zip
```

Vào **+ Add Game**, kéo thả `dist/examples/gridline-bastion.zip`.

---

## Cấu hình

Tạo file `flyarcade.env` cạnh file chạy (hoặc `.env` cạnh `compose.yaml`) dựa trên
[`.env.example`](.env.example). Mọi dòng đều tùy chọn.

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `FLYARCADE_BIND` | `127.0.0.1` | Địa chỉ lắng nghe. Mặc định chỉ máy này truy cập được. |
| `FLYARCADE_PORT` | `8484` | Cổng giao diện. |
| `FLYARCADE_GAME_PORT` | `8485` | Cổng riêng để phục vụ file game (cách ly). Phải khác cổng trên. |
| `FLYARCADE_DATA_DIR` | `./data` | Nơi lưu dữ liệu. |
| `FLYARCADE_PUBLIC_URL`, `FLYARCADE_GAME_PUBLIC_URL` | trống | Địa chỉ công khai khi đặt sau reverse proxy. |
| `FLYARCADE_TRUST_PROXY` | `false` | Chỉ bật khi có reverse proxy của bạn đứng trước. |
| `FLYARCADE_MAX_UPLOAD_MB` / `_MAX_GAME_MB` / `_MAX_LIBRARY_MB` / `_MAX_FILES` / `_MAX_SAVE_KB` | 256 / 512 / 20480 / 5000 / 1024 | Giới hạn. |

Không có biến nào để đặt mật khẩu: mật khẩu được tạo trên trình duyệt ở lần
chạy đầu và chỉ lưu dạng băm.

### Cho thiết bị khác trong mạng nhà (LAN) truy cập

- File chạy: đặt `FLYARCADE_BIND=0.0.0.0`.
- Docker: đặt `FLYARCADE_LISTEN=0.0.0.0` trong `.env`.

Sau đó mở `http://<IP-của-máy>:8484` từ điện thoại/TV. Mở cả **hai** cổng
(8484 và 8485) trên tường lửa của máy. Kết nối LAN là HTTP không mã hóa: chỉ
dùng trong mạng bạn tin tưởng.

### Truy cập từ xa (Internet)

Router gia đình dùng NAT nên bạn bè ngoài mạng **không** tự vào được. Các cách, từ an toàn đến rủi ro:

1. **VPN riêng** (WireGuard, Tailscale…): khuyến nghị. FlyArcade không cần lộ ra Internet.
2. **Reverse proxy có HTTPS** với **hai tên miền** (một cho giao diện, một cho game), ví dụ với Caddy:

   ```
   arcade.example.com { reverse_proxy 127.0.0.1:8484 }
   play.example.com   { reverse_proxy 127.0.0.1:8485 }
   ```

   ```
   FLYARCADE_PUBLIC_URL=https://arcade.example.com
   FLYARCADE_GAME_PUBLIC_URL=https://play.example.com
   FLYARCADE_TRUST_PROXY=true
   ```

   Giữ `FLYARCADE_BIND=127.0.0.1` để chỉ proxy nói chuyện được với FlyArcade.
3. **Mở cổng trực tiếp (port forwarding) không HTTPS: không nên.** Mật khẩu và mã mời sẽ đi qua mạng ở dạng đọc được.

---

## Sử dụng

| Việc | Ở đâu |
|---|---|
| Thêm game | **+ Add Game** → kéo thả `.html` hoặc `.zip` → xem báo cáo kiểm tra → Add |
| Chơi tiếp | Thẻ **Continue playing** ở đầu thư viện, hoặc nút **Continue** trong trang game |
| Menu trong game | `Esc` hoặc nút **Start** của tay cầm: tạm dừng, âm lượng, toàn màn hình, thoát |
| Cập nhật game | Trang game → **Manage → Update** (bản cũ và save được giữ lại, có thể quay về) |
| Mời bạn | **Invitations** → chọn game, thời hạn, số lượt → gửi mã → bạn mở `/join` |
| Thêm người chơi trong nhà | **Settings → Player Profiles** (mỗi người có tiến trình riêng) |
| Tay cầm | **Settings → Controllers**: thử nút, vùng chết, gán nút theo game |
| Sao lưu | **Settings → Backup & Restore** → Create backup → tải file `.zip` về nơi an toàn |
| Tạo game bằng AI | **Settings → Developer & SDK** → *Copy AI prompt*, dán vào công cụ AI, nhập file kết quả |

**Quên mật khẩu:** dừng FlyArcade rồi chạy `flyarcade -reset-password`
(Docker: `docker compose run --rm -i flyarcade -reset-password`).

**Nâng cấp:** dừng, thay file chạy (hoặc image), chạy lại. Trước khi nâng cấu
trúc dữ liệu, FlyArcade tự lưu một bản sao database vào `data/backups/`.

---

## Điều cần biết về an toàn

- Game nhập vào được coi là **mã không tin cậy** và chạy trong sandbox trên origin riêng. Chi tiết và giới hạn: [`docs/SECURITY.md`](docs/SECURITY.md).
- Game mặc định **không có mạng**. Game cần CDN phải được bạn bật *Allow external network* cho riêng game đó; khi bật, game có thể gửi dữ liệu của chính nó ra ngoài.
- Khách mời chỉ thấy đúng một game. Nhưng **mọi thứ đã gửi tới trình duyệt đều có thể bị sao chép**: lời mời không ngăn được khách lưu lại file game.
- File sao lưu chứa toàn bộ dữ liệu (kể cả mật khẩu dạng băm): hãy giữ kín.

## Giới hạn đã biết của V1

- Chưa thử với tay cầm thật, Firefox, Safari, và chưa chạy thử trên Windows/macOS (chỉ biên dịch). Xem [`docs/TEST-PLAN.md`](docs/TEST-PLAN.md).
- Trong sandbox không có IndexedDB, service worker, cookie thật; Web Worker chỉ chạy từ `blob:`. `localStorage` được giả lập và lưu theo người chơi.
- Khởi động lại máy chủ sẽ kết thúc ván đang chơi (tiến trình đã lưu vẫn còn).
- Sao lưu là thao tác thủ công; chưa có lịch tự động.
- Chưa có MCP server (mới thiết kế), chưa có bản dịch giao diện.

## Phát triển

```sh
go run ./cmd/flyarcade          # chạy từ mã nguồn
sh scripts/test.sh              # vet + test Go + test SDK + E2E trình duyệt (cần Node.js & Playwright)
sh scripts/build.sh             # build các nền tảng vào dist/
```

Node.js chỉ dùng cho test; sản phẩm chạy không cần Node.js.

| Tài liệu | Nội dung |
|---|---|
| [PLAN.md](PLAN.md) | Phân tích, phản biện yêu cầu và kế hoạch theo phase |
| [docs/PRODUCT.md](docs/PRODUCT.md) | Phạm vi sản phẩm |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Kiến trúc |
| [docs/SECURITY.md](docs/SECURITY.md) | Mô hình đe dọa và biện pháp |
| [docs/GAME-FORMAT.md](docs/GAME-FORMAT.md), [docs/SDK.md](docs/SDK.md) | Định dạng game và SDK |
| [docs/API.md](docs/API.md) | Các route HTTP |
| [docs/DESIGN-SYSTEM.md](docs/DESIGN-SYSTEM.md) | Hệ thống giao diện |
| [docs/TEST-PLAN.md](docs/TEST-PLAN.md) | Kiểm thử và kết quả |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Lộ trình |
| [DECISIONS.md](DECISIONS.md), [docs/decisions/](docs/decisions/) | Quyết định kỹ thuật |
