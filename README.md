# FlyPlay

**Máy chơi game cá nhân tự host.** Bạn đưa các game HTML do mình tạo (hoặc tạo
bằng AI) vào máy của mình, rồi chơi trên trình duyệt bằng bàn phím hoặc tay cầm.
Không tài khoản đám mây, không quảng cáo, không cần Internet sau khi cài
(trừ khi bạn tự bật đăng nhập Google).

*Your games, your server, your progress.*

- Thư viện game với "Continue playing", tìm kiếm, yêu thích, bộ sưu tập
- Nhập game từ một file HTML hoặc ZIP — có kiểm tra, không bao giờ chạy mã trên máy chủ
- Mỗi game chạy trong khung cách ly: không đọc được thư viện, dữ liệu game khác hay phiên đăng nhập của bạn
- Lưu điểm, save, thành tích, thời gian chơi theo từng người chơi
- Điều khiển bằng tay cầm (cả giao diện lẫn trong game)
- Mời bạn bè chơi **một** game bằng mã có hạn, thu hồi được ngay
- Tài khoản cho người nhà/bạn bè: đăng nhập bằng email + mật khẩu, tùy chọn đăng nhập Google; mỗi người có tiến trình riêng
- Sao lưu và khôi phục toàn bộ bằng một file
- SDK nhỏ + mẫu prompt để AI viết game tương thích

Giao diện và tài liệu kỹ thuật bằng tiếng Anh. Tài liệu chi tiết nằm trong [`docs/`](docs/).

---

## Cài đặt nhanh

### Cách 1 — File chạy (Windows / Linux / macOS)

1. Lấy file phù hợp trong `dist/` (tự build bằng `sh scripts/build.sh`, cần Go 1.26+):
   `flyplay-1.0.0-windows-amd64.exe`, `…-linux-amd64`, `…-linux-arm64` (Raspberry Pi 4/5, NAS ARM), `…-darwin-arm64`.
2. Đặt file vào một thư mục riêng và chạy nó (Windows: nhấp đúp; Linux/macOS: `./flyplay-…`).
3. Mở trình duyệt tại **http://localhost:8484** và tạo mật khẩu chủ máy.

Dữ liệu nằm trong thư mục `data/` cạnh file chạy. Dừng bằng `Ctrl+C`.

### Cách 2 — Docker

```sh
docker compose up -d
docker compose logs flyplay     # xem "Setup code" cho lần chạy đầu
```

Mở **http://localhost:8484**. Vì trình duyệt kết nối vào container từ bên ngoài,
lần đầu bạn cần nhập *Setup code* in trong log. Dữ liệu nằm trong volume
`flyplay-data`. Container chạy bằng user không phải root, hệ thống file chỉ đọc.

| Việc | Lệnh |
|---|---|
| Cấu hình | `cp .env.example .env` rồi bỏ dấu `#` ở dòng cần đổi; `docker compose up -d` để áp dụng |
| Cho máy khác trong mạng nhà vào | đặt `FLYPLAY_LISTEN=0.0.0.0` trong `.env` |
| Xem log / trạng thái | `docker compose logs -f flyplay` · `docker compose ps` (cột STATUS phải là `healthy`) |
| Cập nhật bản mới | `git pull && docker compose up -d --build` (dữ liệu trong volume được giữ) |
| Dừng | `docker compose down` — **đừng thêm `-v`**, cờ đó xóa volume chứa game và save |
| Quên mật khẩu chủ máy | `docker compose stop && docker compose run --rm -i flyplay -reset-password && docker compose up -d` |
| Sao lưu | Trong giao diện: **Settings → Backup & Restore**, tải file `.zip` về |
| Kiểm tra nhanh image | `sh scripts/docker-smoke.sh` (dùng project và volume tạm, tự dọn) |

**Dùng image dựng sẵn thay vì tự build:** mỗi khi đẩy tag dạng `v1.2.3` lên GitHub,
workflow `.github/workflows/docker.yml` build image cho amd64 và arm64 rồi đưa lên
`ghcr.io/<owner>/<repo>`. Đặt `FLYPLAY_IMAGE=ghcr.io/<owner>/<repo>:1.2.3` trong `.env`
và chạy `docker compose up -d --no-build`. Chưa có tag nào được đẩy nên chưa có image công bố.

### Thử ngay với game mẫu

```sh
sh scripts/build-examples.sh      # tạo dist/examples/*.zip
```

Vào **+ Add Game**, kéo thả `dist/examples/gridline-bastion.zip`.

---

## Cấu hình

Tạo file `flyplay.env` cạnh file chạy (hoặc `.env` cạnh `compose.yaml`) dựa trên
[`.env.example`](.env.example). Mọi dòng đều tùy chọn.

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `FLYPLAY_BIND` | `127.0.0.1` | Địa chỉ lắng nghe. Mặc định chỉ máy này truy cập được. |
| `FLYPLAY_PORT` | `8484` | Cổng giao diện. |
| `FLYPLAY_GAME_PORT` | `8485` | Cổng riêng để phục vụ file game (cách ly). Phải khác cổng trên. |
| `FLYPLAY_DATA_DIR` | `./data` | Nơi lưu dữ liệu. |
| `FLYPLAY_PUBLIC_URL`, `FLYPLAY_GAME_PUBLIC_URL` | trống | Địa chỉ công khai khi đặt sau reverse proxy. |
| `FLYPLAY_TRUST_PROXY` | `false` | Chỉ bật khi có reverse proxy của bạn đứng trước. |
| `FLYPLAY_MAX_UPLOAD_MB` / `_MAX_GAME_MB` / `_MAX_LIBRARY_MB` / `_MAX_FILES` / `_MAX_SAVE_KB` | 256 / 512 / 20480 / 5000 / 1024 | Giới hạn. |

| `FLYPLAY_GOOGLE_CLIENT_ID`, `FLYPLAY_GOOGLE_CLIENT_SECRET` | trống | Bật đăng nhập Google (xem bên dưới). Đặt cả hai hoặc bỏ cả hai. |

Không có biến nào để đặt mật khẩu: mật khẩu được tạo trên trình duyệt ở lần
chạy đầu và chỉ lưu dạng băm.

### Cho thiết bị khác trong mạng nhà (LAN) truy cập

- File chạy: đặt `FLYPLAY_BIND=0.0.0.0`.
- Docker: đặt `FLYPLAY_LISTEN=0.0.0.0` trong `.env`.

Sau đó mở `http://<IP-của-máy>:8484` từ điện thoại/TV. Mở cả **hai** cổng
(8484 và 8485) trên tường lửa của máy. Kết nối LAN là HTTP không mã hóa: chỉ
dùng trong mạng bạn tin tưởng.

### Truy cập từ xa (Internet)

Router gia đình dùng NAT nên bạn bè ngoài mạng **không** tự vào được. Các cách, từ an toàn đến rủi ro:

1. **VPN riêng** (WireGuard, Tailscale…): khuyến nghị. FlyPlay không cần lộ ra Internet.
2. **Reverse proxy có HTTPS** với **hai tên miền** (một cho giao diện, một cho game), ví dụ với Caddy:

   ```
   arcade.example.com { reverse_proxy 127.0.0.1:8484 }
   play.example.com   { reverse_proxy 127.0.0.1:8485 }
   ```

   ```
   FLYPLAY_PUBLIC_URL=https://arcade.example.com
   FLYPLAY_GAME_PUBLIC_URL=https://play.example.com
   FLYPLAY_TRUST_PROXY=true
   ```

   Giữ `FLYPLAY_BIND=127.0.0.1` để chỉ proxy nói chuyện được với FlyPlay.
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
| Thêm người chơi trong nhà | **Settings → Player Profiles** (dùng chung phiên của chủ máy, mỗi người có tiến trình riêng) |
| Cho người khác tài khoản riêng | **Settings → Accounts** → mở *New accounts* → họ vào `/signup`. Xong có thể đóng lại. |
| Tài khoản của bạn | Bấm ảnh đại diện góc phải: đổi tên, email, mật khẩu, kết nối Google, xem và đăng xuất các thiết bị |
| Tay cầm | **Settings → Controllers**: thử nút, vùng chết, gán nút theo game |
| Sao lưu | **Settings → Backup & Restore** → Create backup → tải file `.zip` về nơi an toàn |
| Tạo game bằng AI | **Settings → Developer & SDK** → *Copy AI prompt*, dán vào công cụ AI, nhập file kết quả |

**Quên mật khẩu:** FlyPlay không gửi email nên không có "quên mật khẩu" tự phục vụ.
Thành viên nhờ chủ máy đặt mật khẩu mới ở **Settings → Accounts**. Chủ máy thì dừng
FlyPlay rồi chạy `flyplay -reset-password`
(Docker: `docker compose run --rm -i flyplay -reset-password`).

### Tài khoản và quyền

| Vai trò | Được làm |
|---|---|
| **Owner** (chủ máy, duy nhất) | Mọi thứ |
| **Member** (tài khoản đăng ký) | Xem thư viện, chơi mọi game, có save/điểm/lịch sử riêng, quản lý tài khoản của mình. Không thêm/sửa/xóa game, không tạo lời mời, không vào Settings |
| **Guest** (mã mời) | Chỉ một game được mời, đến khi mã hết hạn hoặc bị thu hồi |

Đăng ký **mặc định tắt**. Email chỉ là tên đăng nhập, không được xác minh.

### Bật đăng nhập Google (tùy chọn)

1. Trong Google Cloud Console tạo *OAuth client ID* loại **Web application**.
2. Thêm *Authorized redirect URI*: `<địa chỉ FlyPlay>/auth/google/callback`
   (ví dụ `http://localhost:8484/auth/google/callback`; Google chỉ chấp nhận `http` với `localhost`, còn lại phải là HTTPS).
3. Đặt `FLYPLAY_GOOGLE_CLIENT_ID` và `FLYPLAY_GOOGLE_CLIENT_SECRET`, khởi động lại.

Khi bật, đăng nhập Google cần Internet và là kết nối ra ngoài duy nhất của FlyPlay.
Tài khoản Google không tự nhập vào tài khoản email có sẵn: hãy đăng nhập rồi bấm
**Connect Google** trong trang Account. Người mới chỉ tạo được tài khoản bằng Google khi đăng ký đang mở.

**Nâng cấp từ bản 1.0:** lần đăng nhập đầu, nhập email bạn muốn dùng cùng mật khẩu chủ máy cũ; email đó được gắn vào tài khoản chủ máy.

**Nâng cấp:** dừng, thay file chạy (hoặc image), chạy lại. Trước khi nâng cấu
trúc dữ liệu, FlyPlay tự lưu một bản sao database vào `data/backups/`.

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
- Đăng nhập Google mới được kiểm thử với máy chủ giả lập, **chưa thử với Google thật** (cần Client ID của bạn).
- Không gửi email: không xác minh địa chỉ, không tự đặt lại mật khẩu.
- Dữ liệu và biến môi trường tạo dưới tên cũ FlyArcade (`flyarcade.db`, `FLYARCADE_*`) không được tự chuyển sang.
- Chưa có MCP server (mới thiết kế), chưa có bản dịch giao diện.

## Phát triển

```sh
go run ./cmd/flyplay          # chạy từ mã nguồn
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
