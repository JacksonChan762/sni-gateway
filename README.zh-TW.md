# SNI Gateway

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[English](README.md)

依照網域名稱，將 HTTPS 連線送往不同的 VPN 出口。SNI Gateway 使用 Go 入口，**供應商與自訂 VPN 出口皆由 sing-box 處理**，並提供網頁介面管理出口、路由規則、訂閱及發布。

閘道讀取 TLS 的伺服器名稱指示（SNI），依已發布的規則選擇出口，再透過 VPN 轉送原始連線。TLS 連線維持在用戶端與目的網站之間，閘道不需要網站憑證或私鑰。

**Backend v2** 在 Linux AMD64 預設使用已發佈的 `v2.0.0` 映像，也可在本機建置。兩種方式均沿用後端和 PostgreSQL，無須 Redis。

[安裝](#安裝) · [設定路由](#設定路由) · [維運手冊](docs/OPERATIONS.zh-TW.md) · [API](docs/API.md) · [升級與還原](docs/UPDATES.md) · [快取設計](docs/CACHE.md)

## 需求

- Docker 與支援 `up --wait` 的 Docker Compose v2，以及能存取 Docker daemon 的帳號。
- 安裝需要 Bash 與 OpenSSL；更新需要 Git 與 `flock`。
- 主機 TCP 80、443 及本機回環位址的 8080 連接埠可用。
- VPN 認證資料，或完整的自訂 WireGuard／OpenVPN 設定。

## 安裝

在專案目錄執行以下指令開啟互動選單。

```bash
./sni-gateway.sh
```

按 **1** 安裝或更新。首次安裝時，選單會在 AMD64 下載已發佈的映像，其他架構則在本機建置。已有部署會先辨識後端目前使用的映像。按 **2** 檢查更新、**4** 查看日誌、**5** 備份資料。確認操作時直接按 Enter 即可取消。

按 **7** 切換到 Compose 指定的映像，按 **8** 改用原始碼建置。切換模式會重建後端，現有連線可能中斷。更多指令請參閱[選單及更新指南](docs/UPDATES.md#interactive-menu)。自動化排程可繼續使用以下指令。

| 用途 | 首次安裝 | 後續更新 |
| --- | --- | --- |
| 本機原始碼建置 | `./sni-gateway.sh install --source-build` | `./sni-gateway.sh update --source-build --apply` |
| Compose 指定的發行版 | `./sni-gateway.sh install` | `./sni-gateway.sh update --apply` |

原始碼模式由 Docker 建置前後端，主機無須另裝 Go 和 Node.js。發行版模式從 GHCR 拉取指定映像，可用 `SNI_GATEWAY_IMAGE` 指定私有鏡像或 digest。兩種模式都會準備 sing-box 並等待服務就緒。

若尚無 `.env`，安裝程式會產生隨機管理員密碼及 JWT 密鑰，並限制檔案權限。已有的 `.env` 會保留並檢查認證設定。

開啟 `http://127.0.0.1:8080`，使用 `.env` 中的 `ADMIN_USERNAME` 與 `ADMIN_PASSWORD` 登入。遠端主機可使用 SSH 轉送管理連接埠：

```bash
ssh -L 8080:127.0.0.1:8080 user@gateway-host
```

接著開啟相同的本機網址。`.env` 與資料庫備份含有認證資料和 VPN 設定，請妥善保管。

## 設定路由

1. **建立出口。** 在 **VPN exits** 選擇內建供應商、國家或城市，以及 WireGuard 或 OpenVPN，再填入畫面要求的認證資料。使用自己的 VPN 伺服器時，選擇自訂供應商，匯入 WireGuard `.conf`，或包含必要憑證與金鑰的可攜式 OpenVPN `.ovpn` 設定。
2. **確認出口。** 啟動時會透過 VPN 探測公網 IP。**Running** 表示探測成功；**Unhealthy** 表示失敗。**Check status** 會重新探測目前連線。受管理的 sing-box 出口會停用連線日誌。
3. **新增規則。** 將精確網域或網域尾碼對應至出口。在 **Rules** 按 **New folder** 建立資料夾，就能在新增或編輯手動規則時選擇歸檔位置，也可在指定資料夾內搜尋。刪除資料夾會把其中的規則移至 **Unfiled**。
4. **發佈路由。** 在 **Publish** 依次執行 **Preview routes**、**Check saved rules** 和 **Publish routes**。新連線立即使用新路由。訂閱自動更新只會套用該來源及所需出口，保留未發佈的手動草稿。
5. **啟用存取控制。** 前往 **Access control** 新增信任的來源公網 IP 或 CIDR，勾選強制執行並儲存。全新安裝在完成此步驟前會阻擋轉送。
6. **將用戶端流量送往閘道。** 設定用戶端 DNS 或 hosts，讓指定網域指向閘道，再以 HTTPS 存取。

### 驗證連線

`GET /ready` 只確認 HTTP 和 TLS 入口運作正常。請先發佈 `api.ipify.org` 的精確規則，在已獲准的用戶端將 `GATEWAY_IP` 換成閘道 IP，再執行以下指令。

```bash
curl --noproxy '*' --max-time 30 \
  --resolve api.ipify.org:443:GATEWAY_IP https://api.ipify.org/
```

回應應為所選 VPN 的公網 IP。`--resolve` 將連線送到閘道，同時保留目的網域名稱與 TLS 憑證驗證。

## 架構

```mermaid
flowchart LR
    Client[HTTPS 用戶端] -->|TCP 443 / TLS SNI| Gateway[Go SNI 入口]
    Gateway -->|vpn-net 上的 SOCKS5| Exit[每個出口的 sing-box]
    Exit -->|WireGuard 或 OpenVPN| VPN[VPN 伺服器]
    VPN --> Website[目的網站]
    Admin[管理介面 / API] -->|發布規則| Gateway
    Admin --> Database[(PostgreSQL)]
```

Docker Compose 執行後端與 PostgreSQL。後端提供建置完成的 React 介面，為每個出口管理一個 `singbox-<出口名稱>` 容器，並在發布時切換至準備完成的路由表。

| 連接埠 | 用途 |
| --- | --- |
| 主機 TCP 80 | 允許的來源與符合規則的網域會轉至 HTTPS |
| 主機 TCP 443 | 允許的來源依已發布的 SNI 規則轉送 TLS |
| `127.0.0.1:8080` | 管理介面與 API |
| 容器 TCP 1080 | 各出口在私有 `vpn-net` 網路上的 SOCKS 入口，不對主機公開 |

目的網站的 DNS 查詢經由選定的 VPN。若自訂 OpenVPN 設定以網域名稱指定 VPN 伺服器，建立通道前會先使用本機 DNS 解析該伺服器。

## Backend v2 維運設定

定期出口探測、自動復原、後備切換和歷史清理預設關閉。原有每 12 小時重啟排程與 WireGuard DDNS 檢查獨立運作。每份路由快照只支援一個寫入實例。

| 工作 | 參考文件 |
| --- | --- |
| 設定 VPN、DDNS、資料庫、監控及保留天數 | [繁體中文維運手冊](docs/OPERATIONS.zh-TW.md) |
| 管理 IP、國家和來源政策 | [存取控制](docs/ACCESS-CONTROL.md) |
| 用游標分頁、確認訂閱刪減或擷取 Prometheus 指標 | [API 參考](docs/API.md) |
| 切換版本、備份與回復 | [更新指南](docs/UPDATES.md) |
| 了解本機目錄快取和日後 Redis 接口 | [快取範圍](docs/CACHE.md) |

供應商目錄用本機快取。這個版本沒有 Redis 連線設定。快取不會保存 VPN 密鑰或用於轉發決策。

## 支援範圍

支援帶有 SNI 的 TCP HTTPS，不轉送 QUIC／HTTP3 或沒有 SNI 的 TLS 連線。一般 HTTP 僅對符合規則的網域重新導向 HTTPS。閒置 TLS 連線依 `TLS_IDLE_TIMEOUT` 關閉，閘道停止時也會關閉現有 TLS 連線。

## 開發驗證

建議使用 Go 1.27 最新修補版本及 Node.js 22.12 或以上。CI 會以獨立的 PostgreSQL 16 資料庫執行整合測試。在本機執行時，可設定 `SNI_TEST_DATABASE_URL` 指向允許建立 `pg_trgm` 的專用測試資料庫。

```bash
(cd backend && go test -race ./... && go vet ./...)
python3 -m unittest discover -s scripts/tests -v
bash -n sni-gateway.sh
(cd frontend && npm ci && npm audit && npm run test:licenses && node --experimental-strip-types --test build/exit-config.test.mjs && npm run build)

# 透過 Docker 建置完整程式
docker build -f backend/Dockerfile -t sni-gateway-local:dev .
```

單元測試與映像建置不會建立真實 VPN 通道。完整驗證還需要可用的 VPN 出口，以及經由規則轉送的 HTTPS 請求。

## 授權

Copyright (c) 2026 SNI Gateway contributors.

SNI Gateway 原創程式碼採用 [MIT License](LICENSE)。第三方元件保留各自授權，
詳見[第三方聲明](THIRD_PARTY_NOTICES.md)與
[前端完整授權文字](backend/public/THIRD_PARTY_NOTICES.txt)。
sing-box 是獨立元件，維持 GPL-3.0-or-later 授權。

## 供應商資料與授權

供應商選單使用內建的 [Gluetun 伺服器資料](https://github.com/qdm12/gluetun-servers)快照，並在啟動時及設定的週期檢查目錄更新。OpenVPN 公開 CA 與 TLS 範本取自 Gluetun 供應商定義。VPN 流量由 sing-box 處理。

可從本機上游專案更新內建資料：

```bash
python3 scripts/update_provider_catalog.py /path/to/gluetun-servers
python3 scripts/update_openvpn_templates.py /path/to/gluetun
```

授權文件：[伺服器目錄](backend/internal/catalog/data/LICENSE.gluetun-servers)、[供應商範本](backend/internal/provider/data/LICENSE.gluetun)。舊版[發行說明](docs/releases/v1.1.md)描述的是該版本的架構。
