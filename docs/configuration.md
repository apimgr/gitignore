# Configuration

On first startup, the server creates `{config_dir}/server.yml` and `{config_dir}/secrets.yml`. It does not create `server.d/`; that directory contains only optional drop-ins supplied by the operator. Built-in defaults apply to settings that are not explicitly saved.

```yaml
# {config_dir}/server.yml — base configuration
server:
  address: "[::]"
  # Example value; the generated default is a random available port in 64000–64999.
  port: "64080"
  baseurl: /
  api_version: v1
  mode: production
db:
  driver: sqlite
web:
  cors: "*"
```

```yaml
# {config_dir}/server.d/20-pages.yml — optional override
page:
  contact:
    enabled: true
    captcha: simple
```

The full precedence, from lowest to highest, is built-in defaults, `server.yml`, `server.d/` drop-ins in byte-wise filename order, `secrets.yml`, every-start environment variables, and command-line flags. Maps merge recursively; a higher scalar or list replaces the lower value as a whole. Missing, `null`, empty, or invalid values fall through to the next lower layer unless a key defines an empty value. Invalid values produce one warning naming the file, line, and key. For example, `server.port` in `server.yml` is overridden by a value in a drop-in, then by `PORT`, then by `--port`.

`server.yml`, `secrets.yml`, and each drop-in file use mode `0600`; the `server.d/` directory uses `0700`. The `secrets.yml` file holds credentials such as the operator token, encryption key, SMTP password, and CAPTCHA secret. The server generates required secrets and never returns them in API responses or prints them in full in configuration output.

The server writes a changed setting to the file that supplies its effective value, preserving the file's other content, key order, and comments. A change supplied only by a built-in default is written to `server.yml`. Credentials are written to `secrets.yml`; a credential found elsewhere is moved there at startup. Other settings never move between files, and a write to a read-only source file is refused.

Older installations may have `yaml.d/`; when `server.d/` does not exist, startup renames `yaml.d/` to `server.d/`. If both exist, `server.d/` is used and `yaml.d/` is ignored with a warning. Legacy configuration keys are renamed in place and their original file is backed up as `.bak` before it is changed.

| File | Settings |
|---|---|
| `server.yml` | Base configuration; any non-secret setting may be stored here |
| `server.d/*.yml`, `server.d/*.yaml` | Optional overrides; any setting may be stored in a drop-in |
| `secrets.yml` | Credentials only; this file is merged after drop-ins |

## Configuration paths

The server uses OS-appropriate paths unless overridden. Directory flags and environment variables are read at startup:

| Purpose | Flag | Environment variable |
|---|---|---|
| Configuration | `--config DIR` | `CONFIG_DIR` |
| Data | `--data DIR` | `DATA_DIR` |
| Cache | `--cache DIR` | `CACHE_DIR` |
| Logs | `--log DIR` | `LOG_DIR` |
| Backups | `--backup DIR` | `BACKUP_DIR` |
| Database | — | `DATABASE_DIR` |
| PID file | `--pid FILE` | — |

PID files are skipped in containers. See [Server Operations](SERVER.md) for lifecycle and runtime behavior.

## Settings by area

All paths below are dotted YAML keys. Defaults are the built-in values; settings need not be written unless you want to change them. Unless a row says otherwise, invalid values produce one warning and fall through to the next lower configuration layer. Every non-secret setting may be in `server.yml` or any `server.d/` drop-in; only credentials belong in `secrets.yml`.

### Listener, TLS, database, and cache

| Key | File | Default | Accepted values and validation |
|---|---|---|---|
| `server.port` | Any config file | Random available port in `64000–64999` (container default: `80`) | One port or an HTTP,HTTPS pair, each `1–65535`; invalid values are replaced by a default. On Unix, a configured port below `1024` prompts before available privilege escalation; if declined or no interactive method is available, startup selects and saves an unprivileged `64000–64999` port. A failed escalation exits with an error. A change requires restart. |
| `server.address` | Any config file | `"[::]"` | Listener address; invalid values reset to the default. |
| `server.fqdn` | Any config file | Detected FQDN | Fully qualified domain name; `DOMAIN` has highest hostname-resolution priority. |
| `server.mode` | Any config file | `production` | `production`, `development`, or `debug` (aliases are documented under Environment variables). |
| `debug.pprof` | Any config file | `true` in the debug configuration example | Boolean; effective only while the debug flag is enabled. |
| `debug.log_queries` | Any config file | `true` in the debug configuration example | Boolean; logs SQL queries while debug is enabled. |
| `debug.log_cache` | Any config file | `true` in the debug configuration example | Boolean; logs cache operations while debug is enabled. |
| `debug.log_bodies` | Any config file | `false` in the debug configuration example | Boolean; logs request/response bodies while debug is enabled. |
| `debug.max_body_log_size` | Any config file | `10KB` in the debug configuration example | Positive byte size with B, KB/MB/GB/TB, or KiB/MiB/GiB/TiB units that fits the platform's integer range; invalid values reset to `10KB`. |
| `debug.block_profile_rate` | Any config file | `1` in the debug configuration example | Non-negative profiling rate; `0` disables block profiling. |
| `debug.mutex_profile_fraction` | Any config file | `1` in the debug configuration example | Non-negative profiling fraction; `0` disables mutex profiling. |
| `debug.runtime_endpoints` | Any config file | `true` in the debug configuration example | Boolean; effective only while the debug flag is enabled. |

Debug settings take effect only while the independent debug flag is enabled. Body logging is opt-in and bounded by `max_body_log_size`; structured JSON and form bodies are redacted by sensitive field name, and unsupported body formats are omitted. SQL literal values and bound argument values are not written to logs.

Log files use the six configured kinds (`access`, `server`, `error`, `audit`, `security`, and `debug`). Each kind accepts its documented format, filename, rotation, retention, and compression settings; filenames must be plain names inside the configured log directory. The access log rotates monthly by default, the audit log daily, and the other kinds inherit `defaults.rotate` (`weekly,50MB`). All kinds inherit `defaults.keep` (`none`), which deletes the rotated archive immediately. Format and policy values are validated when configuration loads; invalid per-kind values reset to that kind's default.
| `server.api_version` | Any config file | `v1` | API version path segment. |
| `server.baseurl` | Any config file | `/` | URL path prefix; reverse-proxy prefix headers take precedence. |
| `server.pid` | Any config file | `true` | Boolean. PID files are skipped in containers. |
| `server.daemonize` | Any config file | `false` | Boolean; changing it requires restart. |
| `ssl.enabled` | Any config file | `false` | Boolean; controls TLS on the bound listener. |
| `ssl.cert`, `ssl.key` | Any config file | Empty (auto-detect) | Optional certificate and key paths. |
| `ssl.min_version` | Any config file | `TLS1.2` | `TLS1.2` or `TLS1.3`. |
| `ssl.letsencrypt.enabled` | Any config file | `false` | Boolean. |
| `ssl.letsencrypt.email` | Any config file | `admin@{fqdn}` | ACME account email address. |
| `ssl.letsencrypt.challenge` | Any config file | `http-01` | `http-01`, `tls-alpn-01`, or `dns-01`. |
| `ssl.letsencrypt.staging` | Any config file | `false` | Boolean. |
| `ssl.letsencrypt.dns_provider` | Any config file | Empty | Lowercase lego provider identifier. |
| `ssl.letsencrypt.dns_credentials` | `secrets.yml` | `{}` | Flat map of lego provider environment-variable names to string values. Plaintext is accepted on load then atomically rewritten as `enc:v1:` AES-256-GCM ciphertext using `security.encryption_key`; credentials are decrypted only in memory. All lego DNS providers are supported. |

For `dns-01`, the server validates the configured lego provider without creating a DNS record, then uses it for the ACME request. Provider configuration and issuance failures stop TLS setup and do not silently fall back to a self-signed certificate. RFC 2136 accepts both `DNSUPDATE_*` and legacy `RFC2136_*` credential names; `*_TSIG_FILE` must be a filename inside `{config_dir}/ssl/`. Successful DNS issuance records `dns_validated_at` in `server.db`; changing the provider or any credential clears that marker. App-managed ACME certificates are stored under `{config_dir}/ssl/letsencrypt/{fqdn}/` and are renewed when 30 days or fewer remain.

HTTP-01 is answered on the existing HTTP listener and TLS-ALPN-01 on the existing HTTPS listener; the app does not open a separate challenge port. The certificate authority must reach port 80 or 443 respectively, so configure those listener ports or forward them through the reverse proxy. The daily 03:00 `ssl_renewal` task renews only app-managed Let's Encrypt certificates; system certbot and user-managed local certificates are not renewed by the app.
| `db.driver` | Any config file | `sqlite` | `sqlite` (aliases `sqlite2`, `sqlite3`) or `libsql` (alias `turso`). A connection URL's scheme selects the driver. |
| `db.url` | Any config file | `{data_dir}/db/server.db` | SQLite path/`file:`, or `libsql://`/`https://`. Credential-bearing URLs are stored in `secrets.yml`; rejected URL forms are reported and are not replaced with SQLite. |
| `db.token` | `secrets.yml` | Empty | libsql credential supplied by the operator. |
| `db.pool.max_open` | Any config file | `25` | Positive connection count; for SQLite this sizes the read pool, while the write pool is fixed at one. |
| `db.pool.max_idle` | Any config file | `5` | Maximum idle connections; must be compatible with `max_open`. |
| `db.pool.max_lifetime` | Any config file | `5m` | Duration before a connection is retired. |
| `db.pool.max_idle_time` | Any config file | `1m` | Duration an idle connection may remain open. |
| `db.cache.enabled` | Any config file | `false` | Enable a local SQLite read cache for the remote libSQL driver. |
| `db.cache.path` | Any config file | `{data_dir}/db/cache.db` | Local cache file; used only when enabled. |
| `db.cache.sync_interval` | Any config file | `30s` | Positive duration between remote-to-local cache syncs. |
| `db.cache.offline_mode` | Any config file | `true` | Permit read-only fallback to a cache younger than `max_age` when libSQL is unavailable. |
| `db.cache.max_age` | Any config file | `1h` | Maximum cache age before reads must use the remote database. |
| `cache.type` | Any config file | `memory` | `none`, `memory`, `valkey`, or `redis`. |
| `cache.url` | Any config file | Empty | `valkey://`, `valkeys://`, `redis://`, or `rediss://`; credential-bearing URLs go in `secrets.yml`. If set, the URL takes precedence over individual connection fields. |
| `cache.host` | Any config file | `localhost` | Host name or address; used when `url` is empty. |
| `cache.port` | Any config file | `6379` | Cache service port. |
| `cache.username` | Any config file | Empty | Optional ACL user. |
| `cache.password` | `secrets.yml` | Empty | Optional credential. |
| `cache.db` | Any config file | `0` | Cache database number. |
| `cache.tls` | Any config file | `false` | Boolean; a TLS URL scheme also enables TLS. |
| `cache.tls_skip_verify` | Any config file | `true` when TLS is on | Boolean; set false to verify the certificate chain and hostname. |
| `cache.tls_ca`, `cache.tls_cert`, `cache.tls_key` | Any config file | Empty | Optional file names inside `{config_dir}/ssl/`. |
| `cache.pool_size`, `cache.min_idle` | Any config file | `10`, `2` | Connection-pool counts. |
| `cache.timeout` | Any config file | `5s` | Duration. |
| `cache.prefix` | Any config file | `"{project_name}:"` | Key prefix. |
| `cache.ttl` | Any config file | `1h` | Duration for default cache entries. |
| `proxy.additional` | Any config file | `[]` | IPs, CIDRs, or DNS names; DNS names refresh every five minutes. Private and loopback ranges are trusted automatically. |
| `proxy.client_ip_header` | Any config file | `auto` | `auto` or one supported pinned client-IP header name. |

SQLite uses a single serialized write connection and a query-only read pool. Both use WAL, a 10-second busy timeout, and foreign-key enforcement. The server database stores sliding-window rate limits, the relational audit copy, app secrets, scheduler task state and run history, backup metadata, owner identities and API tokens, temporary IP blocks, and security-report metadata. Audit events are also written to the append-only, hash-chained JSONL log; the database copy supports relational queries. Configuration remains in `server.yml`, ordered `server.d/` files, and `secrets.yml`; it is not stored in the database. libSQL uses the same logical schema with the `srv_` table and index prefix. When the optional local SQLite cache is enabled for libSQL, reads use the synchronized local mirror and refresh from the remote on a cache miss; writes remain remote-first. If the remote is unavailable, the server permits read-only fallback only while the local cache is within `max_age`.

### HTTP, browser, discovery, and localization

| Key | File | Default | Accepted values and validation |
|---|---|---|---|
| `limit.max_body_size` | Any config file | `10MB` | Positive size with a unit. |
| `limit.read_timeout` | Any config file | `30s` | Positive duration with a unit. |
| `limit.write_timeout` | Any config file | `30s` | Positive duration with a unit. |
| `limit.idle_timeout` | Any config file | `120s` | Positive duration with a unit. Timeout changes use a graceful server reload. |
| `web.compression.enabled` | Any config file | `true` | Boolean. |
| `web.compression.level` | Any config file | `5` | Integer from `1` through `9`. |
| `web.compression.types` | Any config file | `text/html`, `text/css`, `text/javascript`, `application/json`, `application/xml` | List of MIME types. |
| `web.cors` | Any config file | `"*"` | `*` allows all origins without credentials; an empty value disables CORS headers; `fqdn`, `remote`, comma-separated origins, or a mix enables a credentialed allow-list that also includes normalized `DOMAIN` entries and learned origins. A trusted proxy host is learned after `web.url_detection.min_samples` requests from that host within `web.url_detection.sample_window`. |
| `web.csrf.enabled` | Any config file | `true` | Boolean; disable only for API-only deployments without browser forms. CSRF applies to mutating frontend routes, not API routes. |
| `web.csrf.token_length` | Any config file | `32` | Token length in bytes. |
| `web.csrf.cookie_name` | Any config file | `csrf_token` | Cookie name. |
| `web.csrf.header_name` | Any config file | `X-CSRF-Token` | Header name. |
| `web.csrf.secure` | Any config file | `auto` | `auto`, `true`, or `false`; `auto` follows HTTPS detection. |
| `web.csrf.exempt_paths` | Any config file | `[]` | Frontend path glob patterns only. Backend routes are outside CSRF scope. |
| `web.healthz.root.enabled` | Any config file | `false` | Boolean; toggles the direct `/healthz` alias. |
| `web.url_detection.learning` | Any config file | `true` | Boolean; enables learning from trusted reverse-proxy hosts. |
| `web.url_detection.min_samples` | Any config file | `3` | Integer from 1 to 1000; trusted-proxy requests from one host required before it counts as learned. |
| `web.url_detection.sample_window` | Any config file | `5m` | Duration from 1 minute to 24 hours for host samples. |
| `web.url_detection.log_changes` | Any config file | `true` | Boolean; logs when a reverse-proxy origin becomes learned. |
| `web.url_detection.live_reload` | Any config file | `true` | Boolean; applies learned origins to request-time CORS and CSP without restart. |
| `i18n.default_language` | Any config file | `en` | Supported locale code. |
| `i18n.available_languages` | Any config file | Every embedded locale; this project supports `en`, `ar`, `de`, `es`, `fr`, `it`, `ja`, and `zh` | List of supported locale codes; may be narrowed, but never below the required six (`en`, `es`, `fr`, `ar`, `de`, `it`). Unsupported languages fall back to English. |
| `web.api_contact` | Any config file | Empty | Public API contact value for discovery. |
| `web.llms.include_endpoints` | Any config file | `true` | Boolean; internal metrics, debug, and maintenance routes are excluded. |
| `web.llms.include_schemas` | Any config file | `false` | Boolean; controls the OpenAPI schema section. |
| `web.llms.custom_sections` | Any config file | `[]` | Markdown sections appended to generated discovery output. |
| `web.announcements.enabled` | Any config file | `true` | Boolean. |
| `web.announcements.messages[].id` | Any config file | No entries | Unique message identifier. |
| `web.announcements.messages[].type` | Any config file | `info` | `info`, `warning`, `error`, or `success`; unknown types are not rendered. |
| `web.announcements.messages[].title`, `message` | Any config file | Empty; no messages by default | Plain text; a non-empty message is required. |
| `web.announcements.messages[].start`, `end` | Any config file | Unset | Optional RFC 3339 timestamps; outside this UTC window the message is not rendered. |
| `web.announcements.messages[].dismissible` | Any config file | `false` | Boolean; a dismissible message has a no-JavaScript POST form and stores its ID in the visitor's `dismissed_announcements` cookie. |

Announcements render in configuration order after the skip links and before the shared header. IDs must be unique, lowercase letters or digits followed by lowercase letters, digits, `_` or `-`, and no more than 64 characters. The preferences page omits the dismissal form so its settings form remains the only page form.

```yaml
web:
  announcements:
    enabled: true
    messages:
      - id: scheduled-maintenance
        type: warning
        title: Scheduled maintenance
        message: Service may be unavailable during the maintenance window.
        start: "2026-12-01T02:00:00Z"
        end: "2026-12-01T04:00:00Z"
        dismissible: true
```

### Branding and SEO

These keys may live in any configuration file. Empty image values use embedded defaults. The UI theme accepts `dark`, `light`, or `auto`; a valid accent `#RRGGBB` color is adjusted separately for dark and light themes to reach 4.5:1 contrast. Invalid values are ignored with one warning.

| Key | Default | Validation or behavior |
|---|---|---|
| `branding.title` | `{project_name}` | Display title. |
| `branding.tagline`, `branding.description` | Empty | Text. |
| `branding.favicon`, `branding.logo` | Empty | HTTPS URL, data URI, or a file name in `{config_dir}/assets/`. |
| `branding.content.about`, `.privacy`, `.terms` | Built-in content | Project page content; `privacy` extends built-in privacy text, `about` extends the page, and `terms` overrides built-in terms. |
| `branding.content.footer` | Built-in footer | HTML is sanitized; empty/whitespace disables the custom branding block. |
| `seo.keywords` | `[]` | List of keywords. |
| `seo.sitemap.max_urls` | `50000` | Maximum URLs in one sitemap file; values above the protocol limit are capped at `50000`. Larger catalogs use numbered sitemap files and an index. |
| `seo.sitemap.include_images` | `false` | Reserved for public resource image entries; embedded GitIgnore templates have no image URLs. |
| `seo.feed.max_items` | `50` | Maximum public items per Atom and RSS feed, from `1` through `200`. This catalog has no timestamped public item pages, so both feeds are valid and empty. |
| `seo.feed.title` | Application title | Optional Atom/RSS channel title. |
| `seo.author` | Empty | Author or organization text. |
| `seo.og_image` | Empty | Image URL/data URI/local asset name. |
| `seo.twitter_handle` | Empty | `@handle`. |
| `seo.title_separator` | `" - "` | Text between title and tagline; values longer than 8 characters use the default. |
| `seo.meta_tags` | `{}` | Map of name to content; at most 20 valid entries, invalid tag names/characters/length are rejected. |
| `seo.canonical` | Empty | Absolute HTTPS URL; empty uses request origin. |
| `seo.noindex` | `false` | Boolean; sets `noindex,nofollow` on all pages. |
| `seo.opengraph.enabled` | `true` | Boolean. |
| `seo.opengraph.type` | `website` | OpenGraph type. |
| `seo.opengraph.site_name` | Empty | Empty falls back to `branding.title`. |
| `seo.twitter.enabled` | `true` | Boolean. |
| `seo.twitter.card` | `summary_large_image` | `summary` or `summary_large_image`. |
| `seo.twitter.creator` | Empty | Creator `@handle`. |
| `seo.verification.google`, `.bing`, `.yandex`, `.baidu`, `.pinterest`, `.facebook` | Empty | Verification code; invalid formats are logged and ignored. |
| `seo.verification.custom` | `[]` | Additional validated verification tags. |
| `web.ui.theme` | `dark` | `dark`, `light`, or `auto`; user preference cookie takes precedence. |
| `web.ui.accent` | Empty (built-in color) | `#RRGGBB`; contrast is adjusted per theme and emitted as `/static/css/accent.css`. Invalid values are ignored with one warning. |

### Security, abuse controls, and owner tokens

| Key | File | Default | Accepted values and validation |
|---|---|---|---|
| `limit.read.requests`, `.window` | Any config file | `120`, `60` | Requests and seconds; always active, per IP or valid token. |
| `limit.write.requests`, `.window` | Any config file | `10`, `60` | Requests and seconds. |
| `limit.health.requests`, `.window` | Any config file | `120`, `60` | Requests and seconds. |
| `limit.strict.requests`, `.window` | Any config file | `10`, `900` | Requests and seconds for token reveal, rotate, restore, issue, and primary revoke attempts; keyed by owner or IP. |
| `limit.auth_failures.requests`, `.window` | Any config file | `5`, `900` | Failed auth attempts per IP; once reached, all requests from that IP are locked out until the window expires. |
| `limit.global_burst` | Any config file | `240` | Per-minute total ceiling. There is no `enabled` switch. |
| `security.reports.retention_days` | Any config file | `365` | Days after closure; open reports are never purged. |
| `security.blocklists.enabled` | Any config file | `true` | Boolean; built-in `firehol_level1` remains active. |
| `security.blocklists.extra_sources[]` | Any config file | `[]` | Each source has `id` (unique `a-z0-9_`, not `firehol_level1`), `type` (`ip` or `domain`), HTTPS `url`, and `enabled` (`true` by default). |
| `security.allowlist[]` | Any config file | `[]` | Entries have `cidr` (IP/CIDR) and optional `description`. |
| `security.blocked_ips[]` | Any config file | `[]` | Entries have `cidr` and `reason`. |
| `security.abuse_detection.request_flood.multiplier` | Any config file | `10` | Multiplier over the configured per-class rate limit before an address is temporarily blocked. |
| `security.abuse_detection.request_flood.window` | Any config file | `60s` | Sliding observation window for request-flood detection. |
| `security.abuse_detection.request_flood.block_duration` | Any config file | `1h` | Duration of an automatic IP block; expired entries are removed by the scheduler. |
| `security.abuse_detection.auto_block_ip` | Any config file | `true` | Persist a temporary block after the request-flood threshold is reached. |
| `security.abuse_detection.auto_alert` | Any config file | `true` | Send the configured security alert for an automatic flood block when email delivery is available. |
| `geoip.enabled` | Any config file | `true` | Boolean. Lookup failures fail open. |
| `geoip.deny_countries`, `.allow_countries` | Any config file | `[]`, `[]` | Uppercase ISO 3166-1 alpha-2 codes. If both are set, `allow_countries` wins. |
| `geoip.presets` | Any config file | `{}` | Operator-authored map of preset names to country-code lists; never applied automatically. |
| `data.security_dir` | Any config file | `{data_dir}/security` | Directory path; databases under this path are external data, not embedded. |
| `data.cve.source` | Any config file | `https://services.nvd.nist.gov/rest/json/cves/2.0` | NVD API URL. |
| `data.cve.filter_by_cpe` | Any config file | `false` | Boolean; the default downloads the full unfiltered feed. |
| `data.cve.api_key` | `secrets.yml` | Empty | Optional NVD key. |
| `data.trivy.enabled` | Any config file | `false` | Boolean; disabled Trivy data is omitted from health checks. |
| `data.trivy.source` | Any config file | `ghcr.io/aquasecurity/trivy-db:2` | OCI image reference for the Trivy database. |
| `token.max_linked` | Any config file | `25` | Maximum active linked tokens per owner. |
| `token.cookie_max_age` | Any config file | `1y` | Duration for sliding owner cookie lifetime. |
| `token.idle_purge_days` | Any config file | `0` (never) | Days; purges only owners with no resources. |

The owner cookie name is recorded in `IDEA.md`. When a deployment changes an older mixed-case name to a compliant lowercase name, `owner_token_legacy` records the old name during the migration window. The server checks the new cookie first, migrates a valid legacy value on first use, and expires the old cookie; API requests never use cookie authentication.

### Pages, contact delivery, privacy, and analytics

| Key | File | Default | Accepted values and validation |
|---|---|---|---|
| `page.contact.enabled` | Any config file | `true` | Boolean; false makes contact GET/POST routes return 404. |
| `page.contact.captcha` | Any config file | `simple` | `simple`, `recaptcha`, or `hcaptcha`; external providers require site and secret keys. |
| `page.contact.captcha_site_key` | Any config file | Empty | Public key for selected external CAPTCHA. |
| `page.contact.captcha_secret_key` | `secrets.yml` | Empty | Secret key for selected external CAPTCHA. |
| `page.contact.success_message` | Any config file | Built-in success text | Text shown after successful submission. |
| `page.contact.antispam.honeypot` | Any config file | `true` | Boolean; silently drops submissions with the hidden field filled. |
| `page.contact.antispam.min_fill_seconds` | Any config file | `3` | Minimum form-open time in seconds. |
| `page.contact.antispam.max_age_seconds` | Any config file | `43200` | Form-token validity in seconds. |
| `page.contact.antispam.per_ip` | Any config file | `5` | Accepted submissions per client IP in the configured window. |
| `page.contact.antispam.per_email` | Any config file | `3` | Accepted submissions per sender email in the configured window. |
| `page.contact.antispam.global` | Any config file | `60` | Accepted submissions globally in the configured window. |
| `page.contact.antispam.window` | Any config file | `1h` | Rate-limit window duration. |
| `page.contact.antispam.max_links` | Any config file | `10` | Maximum links in free-text fields; links must use this site's host. |
| `page.contact.antispam.reject_markup` | Any config file | `true` | Boolean; rejects HTML, entity-encoded angle brackets, and BBCode. |
| `page.contact.antispam.blocked_words` | Any config file | `[]` | Case-insensitive substrings rejected in name, subject, or message. |
| `page.contact.antispam.blocked_email_domains` | Any config file | `[]` | Sender email domains rejected by the filter. |
| `page.contact.antispam.strikes` | Any config file | `3` | Rejections from one IP within the window before form ban; `0` disables. |
| `page.contact.antispam.ban_hours` | Any config file | `24` | Ban duration in hours after reaching the strike threshold. |
| `page.contact.antispam.review_min_seconds` | Any config file | `2` | Minimum time the review step must be displayed before confirmation. |
| `page.contact.antispam.review_max_seconds` | Any config file | `900` | Review-token validity in seconds. |
| `page.contact.antispam.duplicate_window_hours` | Any config file | `24` | Duplicate-message suppression window in hours. |
| `page.help.content`, `page.help.mcp` | Any config file | Built-in help / empty project expansion | Markdown text; MCP content supplements the generated base help. |
| `contact.admin.email` | Any config file | Operator email on first install; otherwise required | Private alert destination; empty produces startup warning. |
| `contact.security.email` | Any config file | `security@{fqdn}` | Public security contact; empty falls back to admin email. |
| `contact.abuse.email` | Any config file | Empty | Public only when configured; fallback is general, then admin. |
| `contact.general.email` | Any config file | Empty | Fallback for abuse/DMCA/privacy delivery; then admin. |
| `contact.dpo.name`, `.email` | Any config file | Empty | DPO name and address; email display falls back to general, not admin. |
| `contact.{admin,security,abuse,general}.webhooks.{name}` | Any config file | Empty map | Named webhook URLs; URLs and generated per-webhook signing secrets are stored in `secrets.yml`. Generic webhook URLs must use HTTPS. |
| `tracking.type` | Any config file | Empty (disabled) | `google`, `matomo`, `piwik`, `owa`, `fathom`, `plausible`, `umami`, `simple`, or `cloudflare`; `none` also disables. |
| `tracking.id` | Any config file | Empty | Provider-specific: Google UA/G ID, Matomo/Piwik integer, Umami UUID, Plausible domain, or non-empty provider token/site ID. |
| `tracking.url` | Any config file | Empty | Required for Matomo, Piwik, OWA, and Umami; optional for Fathom/Plausible; unused by Google, Simple Analytics, and Cloudflare. Provided values must parse as URLs. |
| `privacy.data.sold` | Any config file | `false` | Boolean; controls sale/sharing copy and whether CCPA opt-out appears. |
| `privacy.data.stored_on_server` | Any config file | `true` | Boolean. |
| `privacy.data.sharing[]` | Any config file | Built-in sharing descriptions | Each item has `condition`, `when`, and `data` text. |
| `privacy.retention.period` | Any config file | Built-in retention statement | Text shown on the privacy page. |
| `privacy.retention.export_available`, `.deletion_available` | Any config file | `true`, `true` | Booleans controlling published rights. |
| `privacy.consent.show_until_acknowledged` | Any config file | `true` | Boolean. The consent banner itself is always enabled. |
| `privacy.consent.message`, `.message_if_sold` | Any config file | Built-in consent messages | Text selected by `privacy.data.sold`. |
| `privacy.consent.policy.text`, `.policy.url` | Any config file | `Privacy Policy`, `/server/privacy` | Link label and URL. |
| `privacy.consent.buttons.decline`, `.accept` | Any config file | `Decline`, `I Agree` | Button labels. |
| `privacy.consent.position` | Any config file | `bottom` | Banner position. |
| `privacy.consent.show_preferences` | Any config file | `true` | Boolean. |
| `privacy.consent.preferences_text` | Any config file | `Manage Preferences` | Preference control label. |
| `privacy.cookies.essential.enabled` | Any config file | `true` (always on) | Essential cookies cannot be disabled. |
| `privacy.cookies.essential.description` | Any config file | Built-in required-cookie description | Text. |
| `privacy.cookies.preferences.enabled` | Any config file | `true` | Boolean. |
| `privacy.cookies.preferences.description` | Any config file | Built-in preference-cookie description | Text. |
| `privacy.cookies.analytics.enabled` | Any config file | `true` | Boolean; analytics still requires configured tracking and visitor consent. |
| `privacy.cookies.analytics.description`, `.description_suffix_not_sold`, `.description_suffix_sold` | Any config file | Built-in descriptions | Text; sold/not-sold suffix selected by `privacy.data.sold`. |
| `privacy.third_party.services[]` | Any config file | `[]` | Each entry has `name`, `purpose`, `data_sent`, and `policy_url`. |

### Notifications, scheduling, metrics, backups, and overlays

| Key | File | Default | Accepted values and validation |
|---|---|---|---|
| `notify.email.smtp.host` | Any config file | Empty (autodetect) | Host name/IP; configured host is tested at startup and reload. |
| `notify.email.smtp.port` | Any config file | `587` | SMTP port; `SMTP_PORT` must be a positive integer. |
| `notify.email.smtp.username` | Any config file | Empty | Optional SMTP username. |
| `notify.email.smtp.password` | `secrets.yml` | Empty | SMTP password; never logged or returned. |
| `notify.email.smtp.tls` | Any config file | `auto` | `auto`, `starttls`, `tls`, or `none`; invalid values reset to default. |
| `notify.email.from.name` | Any config file | App title | Sender display name. |
| `notify.email.from.email` | Any config file | `no-reply@{fqdn}` | Sender address. |
| `notify.email.reply_to` | Any config file | Empty | Optional Reply-To address. |
| `notify.email.events.{startup,shutdown,backup_complete,backup_failed,ssl_expiring,ssl_renewed,ssl_renewal_failed,security_alert,scheduler_error,update_available,update_installed,update_failed,update_staged,database_error}` | Any config file | Per-event boolean switches; defaults: startup/shutdown/backup_complete/ssl_renewed/update_available false; backup_failed/ssl_expiring/ssl_renewal_failed/security_alert/scheduler_error/update_installed/update_failed/update_staged/database_error true | Boolean; email delivery still requires working SMTP. |
| `notify.webui.position` | Any config file | `top-right` | `top-right`, `top-left`, `bottom-right`, or `bottom-left`. |
| `notify.webui.duration` | Any config file | `3` seconds | Non-negative integer; applies to success/info toasts and `0` means manual dismissal. |
| `notify.webui.warning_duration` | Any config file | `5` seconds | Non-negative integer; applies to warnings and `0` means manual dismissal. Errors always require manual dismissal. |
| `notify.disk_low.enabled` | Any config file | `true` | Boolean. |
| `notify.disk_low.threshold_percent` | Any config file | `85` | Disk-use percentage. |
| `notify.disk_low.check_interval` | Any config file | `5m` | Duration. |
| `notify.disk_low.repeat` | Any config file | `24h` | Duration between repeat alerts. |
| `notify.database_error.enabled` | Any config file | `true` | Boolean; enables the consecutive database-probe alert. |
| `notify.database_error.failures` | Any config file | `3` | Positive count of consecutive failed probes before alerting; invalid values reset to `3`. |
| `notify.database_error.check_interval` | Any config file | `1m` | Positive duration; invalid values reset to `1m`. |
| `notify.database_error.repeat` | Any config file | `24h` | Positive repeat duration while probes continue failing; invalid values reset to `24h`. |
| `scheduler.timezone` | Any config file | `America/New_York` | IANA timezone name; invalid zone warns and uses the default. |
| `scheduler.catch_up_window` | Any config file | `1h` | Duration for missed-task catch-up. |
| `scheduler.tasks.{task}.enabled` | Any config file | Built-in tasks enabled except `backup_hourly` | Boolean; scheduler itself is always on. |
| `scheduler.tasks.{task}.schedule` | Any config file | Built-in cron/`@every` schedule | Valid scheduler expression; invalid settings reset to task defaults. |
| `scheduler.tasks.{task}.retry_on_fail`, `.retry_delay` | Any config file | Task-specific; update tasks use enabled retry and `1h` delay | Boolean and duration. `backup` may additionally set `retention`. |
| `metrics.enabled` | Any config file | `true` | Boolean. |
| `metrics.root.enabled` | Any config file | `true` | Boolean; toggles root `/metrics` aliases. |
| `metrics.auth.allow_unauthenticated` | Any config file | `false` | Boolean; only for firewalled networks. |
| `metrics.auth.tokens.prometheus`, `.grafana`, `.loki` | `secrets.yml` | Generated service-specific `mtr_` tokens | Bearer token values; generated if empty. |
| `metrics.include_system`, `.include_runtime` | Any config file | `true`, `true` | Booleans. |
| `metrics.loki.max_entries`, `.max_age` | Any config file | `1000`, `1h` | Positive entry count and duration. |
| `metrics.duration_buckets`, `.size_buckets` | Any config file | `[0.001,0.005,0.01,0.025,0.05,0.1,0.25,0.5,1,2.5,5,10]`, `[100,1000,10000,100000,1000000,10000000]` | Numeric histogram bucket lists. |
| `backup.retention.max_backups` | Any config file | `1` | Integer `1–365`; zero is invalid and resets to `1`. |
| `backup.retention.keep_weekly`, `.keep_monthly`, `.keep_yearly` | Any config file | `0`, `0`, `0` | Integers `0–52`, `0–12`, `0–10`; zero disables that retention tier. |
| `backup.retention.max_total_size` | Any config file | `10%` | Percent or byte-size; zero disables size cap. |
| `backup.encryption_password` | `secrets.yml` | Empty | Optional; stored encrypted at rest as `enc:v1:`. Legacy plaintext migrates at startup. If ciphertext cannot be decrypted, scheduled backups fail closed with `backup.password_unreadable`; they never create an unencrypted archive. |
| `restore.max_archive_size`, `.max_expanded_size`, `.max_file_size` | Any config file | `1G`, `4G`, `512M` | Byte sizes with units. |
| `restore.max_files`, `.max_ratio` | Any config file | `10000`, `100` | Positive integers. |
| `server.update.branch` | Any config file | `stable` | `stable`, `beta`, or `devel`; `daily`, `rolling`, `dev`, `development` normalize to `devel`. |
| `server.update.auto_install` | Any config file | `false` | Boolean; scheduled checks notify only unless enabled. |
| `server.update.defer_days` | Any config file | `0` | Integer `0–365`; ignored for `devel`. |
| `server.update.cli_min_version` | Any config file | Empty | Optional minimum CLI version returned by autodiscovery. |
| `cli.binary_download.dir` | Any config file | `{data_dir}/cli` | Operator-provisioned CLI release files (`version.txt`, `sha256.txt`, and platform binaries). Relative paths resolve under the data directory. |
| `cli.binary_download.require_auth` | Any config file | `false` | Require a valid Bearer token when downloading published CLI binaries. |
| `tor.expose` | Any config file | `false` | Explicitly advertise the runtime-derived onion address in API autodiscovery. |
| `tor.contact_email` | Any config file | Empty | Optional email shown only on Tor responses; never falls back to clearnet contact information. The onion address itself is runtime state read from Tor's hidden-service hostname file. |
| `tor.binary` | Any config file | Empty | Optional executable path; empty selects automatic detection. A configured path must identify an installed Tor executable. |
| `tor.use_network` | Any config file | `false` | Boolean; when true, app-owned outbound requests may use Tor. Inbound request data cannot choose outbound destinations. |
| `tor.max_circuits` | Any config file | `32` | Integer passed to Tor as `MaxClientCircuitsPending`; Tor validates the generated directive. |
| `tor.startup_timeout` | Any config file | `60` seconds | Integer seconds in the inclusive range `10–300`; other values reset to `60`. Bounds waiting for the runtime control-port file. |
| `tor.circuit_timeout` | Any config file | `60` seconds | Integer seconds passed to Tor as `CircuitBuildTimeout`; Tor validates the generated directive. |
| `tor.bootstrap_timeout` | Any config file | `180` seconds | Integer seconds; bounds network bootstrap and hidden-service startup. Timeout leaves the clearnet server running. |
| `tor.safe_logging` | Any config file | `true` | Boolean; when true, Tor scrubs sensitive information from its logs. |
| `tor.max_streams_per_circuit` | Any config file | `100` | Integer passed to Tor as `HiddenServiceMaxStreams`; Tor validates the generated directive. |
| `tor.close_circuit_on_stream_limit` | Any config file | `true` | Boolean; passed to Tor as `HiddenServiceMaxStreamsCloseCircuit` (`true`/`false` becomes `1`/`0`). |
| `tor.bandwidth_rate` | Any config file | `1 MB` | Tor bandwidth-size value, such as `1 MB` or `500 KB`, applied per second; Tor validates the generated directive. |
| `tor.bandwidth_burst` | Any config file | `2 MB` | Tor bandwidth-size value, such as `2 MB` or `1 MB`, applied per second; Tor validates the generated directive. |
| `tor.max_monthly_bandwidth` | Any config file | `100 GB` | Tor accounting size or `unlimited`; accounting warnings are emitted at 80%, 90%, and 95%. |
| `tor.num_intro_points` | Any config file | `3` | Integer in the inclusive range `3–10`; other values reset to `3`. |
| `tor.virtual_port` | Any config file | `80` | Integer virtual port exposed on the `.onion` address; Tor validates the generated directive. |
| `i2p.enabled` | Any config file | `true` in containers, `false` elsewhere | Boolean; `--i2p` then `I2P_ENABLED` override the config value. |
| `i2p.binary` | Any config file | Empty (auto-detect) | Optional `i2pd` executable path. |
| `i2p.sam_address` | Any config file | `127.0.0.1:7656` | SAMv3 host:port. |
| `i2p.virtual_port` | Any config file | `80` | I2P destination virtual port. |
| `i2p.inbound_length`, `.outbound_length` | Any config file | `3`, `3` | Positive tunnel hop counts. |
| `i2p.inbound_quantity`, `.outbound_quantity` | Any config file | `5`, `5` | Positive tunnel counts. |
| `i2p.signature_type` | Any config file | `7` | I2P signing algorithm identifier. |
| `i2p.bootstrap_timeout` | Any config file | `300` seconds | Positive startup timeout. |

`server.token`, `security.encryption_key`, metrics tokens, webhook signing secrets, runtime-derived `notify.email.enabled`, and paths stored in the database are not ordinary area-file settings. Generated credentials and operator-provided credentials belong in `secrets.yml`. Settings not listed above because the AI.md feature definition does not state their default or validation are called out to the project owner for specification repair; this reference does not infer those values from implementation code.


### Additional public web settings

The following `web.*` settings may live in any configuration file. They are distinct from the `server.*` settings above.

| Key | Default | Accepted values and validation |
|---|---|---|
| `web.hsts.enabled` | `true` | Boolean; disable only for HTTP-only deployments. |
| `web.hsts.max_age_seconds` | `63072000` | HSTS lifetime in seconds (two years). |
| `web.hsts.include_subdomains`, `.preload` | `true`, `true` | Booleans. |
| `web.reports.rate_limit_per_minute` | `60` | Maximum public reports per minute per IP. |
| `web.reports.rate_limit_per_ip_burst` | `10` | Short-burst allowance per IP. |
| `web.headers.coop`, `.coep`, `.corp` | `unsafe-none`, `unsafe-none`, `cross-origin` | Cross-origin policy header values. Defaults preserve general embedding compatibility. |
| `web.headers.referrer_policy` | `strict-origin-when-cross-origin` | Referrer policy for pages; set `no-referrer` for stricter privacy requirements. |
| `web.headers.origin_agent_cluster` | `true` | Boolean; emits `Origin-Agent-Cluster: ?1`. |
| `web.headers.cross_domain_policies` | `none` | Adobe cross-domain policy value. |
| `web.headers.dns_prefetch_control` | Empty (omit header) | Empty omits the header; `off` disables DNS prefetch. |
| `web.headers.honor_sec_gpc`, `.honor_dnt` | `true`, `false` | Booleans; Sec-GPC is honored by default; DNT is opt-in. |
| `web.headers.sec_fetch_validation` | `true` | Boolean; validates cross-site state-changing frontend requests only. |
| `web.headers.server_timing_in_debug_only` | `true` | Boolean; prevents Server-Timing output in production. |
| `web.headers.clear_site_data.on_token_revocation`, `.on_consent_withdrawal` | `true`, `true` | Booleans controlling Clear-Site-Data on the named actions. |
| `web.headers.clear_site_data.execution_contexts` | `false` | Boolean opt-in to close SPA execution contexts. |
| `web.headers.nel.enabled` | `true` | Boolean. |
| `web.headers.nel.max_age_seconds` | `2592000` | NEL lifetime in seconds (30 days). |
| `web.headers.nel.include_subdomains` | `true` | Boolean. |
| `web.headers.nel.sample_rate` | `1.0` | Number from `0.0` through `1.0`. |
| `web.csp.enabled` | `true` | Boolean. |
| `web.csp.mode` | `enforce` | `enforce` or `report-only`. |
| `web.csp.*_src_extra`, `*_src_override` | Empty | Per-directive append/replace settings for `default_src`, `script_src`, `style_src`, `img_src`, `font_src`, `connect_src`, `media_src`, `worker_src`, `manifest_src`, `frame_src`, `frame_ancestors`, `base_uri`, `form_action`, and `object_src`. Append values extend the safe default; override values replace only the named directive. |
| `web.csp.reports_enabled` | `true` | Boolean; sends sampled violations to the server reports endpoint. |
| `web.csp.reports_sample_rate` | `1.0` | Number from `0.0` through `1.0`. |
| `web.robots.allow` | `[/, /api]` | Paths published as crawler `Allow` rules. |
| `web.robots.deny` | `[]` | Paths published as crawler `Disallow` rules; no AI-specific crawler setting exists. |
| `web.security.report_url` | Project GitHub private vulnerability-report URL | Absolute URL used as primary security.txt contact. |
| `web.security.contact` | `security@{fqdn}` | Secondary security contact value. |
| `web.security.expires` | One year from generation | Expiry date is renewed yearly. |
| `web.security.policy` | Empty (built-in safe-harbor policy) | Markdown body for the disclosure policy. |
| `web.well_known.unsupported_behavior` | `404` | Unknown well-known resources never redirect. |
| `web.well_known.webfinger.enabled`, `.openid_configuration.enabled`, `.assetlinks.enabled`, `.apple_app_site_association.enabled`, `.mta_sts.enabled`, `.oauth_protected_resource.enabled`, `.oauth_authorization_server.enabled`, `.gpc.enabled`, `.nodeinfo.enabled`, `.openpgpkey.enabled` | `false` for each | Boolean feature gates; enable only when the corresponding identity, provider, federation, mail, privacy-signal, or key-publication capability is configured. |

### Compliance, maintenance, and logging

| Key | File | Default | Accepted values and validation |
|---|---|---|---|
| `compliance.gdpr`, `.ccpa`, `.hipaa`, `.soc2`, `.pci_dss`, `.iso27001`, `.fedramp`, `.lgpd`, `.pipeda`, `.appi`, `.pdpa` | Any config file | `false` for each | Boolean declarations; compliance mode may require encrypted backups and operator controls. |
| `maintenance.cleanup.disk_threshold` | Any config file | `90` | Percentage; cleanup starts above 90% disk use. |
| `maintenance.cleanup.log_retention_days` | Any config file | `7` | Delete logs older than this many days during cleanup. |
| `maintenance.notify.on_enter`, `.on_exit` | Any config file | `true`, `true` | Booleans for notifications when entering and exiting maintenance mode. |
| `maintenance.self_healing.max_attempts` | Any config file | `0` | Non-negative integer; `0` retries without a limit. |
| `maintenance.self_healing.retry_interval` | Any config file | `30s` | Duration between retry attempts. Self-healing is always on. |
| `log.level` | Any config file | Mode-derived (`info` in production; `debug` in development/debug) | `debug`, `info`, `warn`, or `error`; explicit value overrides mode-derived level. |
| `log.defaults.custom` | Any config file | Empty | Custom format string used when a log kind selects custom format. |
| `log.defaults.rotate` | Any config file | `weekly,50MB` | Rotation by time, size, or both. |
| `log.defaults.keep` | Any config file | `none` | `none`, count, duration, or `forever`. |
| `log.access.format` | Any config file | `apache` | `apache`, `nginx`, `json`, or `custom`. |
| `log.access.rotate` | Any config file | `monthly` | Rotation policy. |
| `log.server.format`, `.error.format` | Any config file | `text`, `text` | `text` or `json`. |
| `log.audit.enabled` | Any config file | `true` | Boolean. |
| `log.audit.format` | Any config file | `json` | JSON only; audit logs must remain machine-parseable. |
| `log.audit.rotate` | Any config file | `daily` | Rotation policy. |
| `log.audit.filename` | Any config file | `audit.log` | Log file name. |
| `log.audit.keep` | Any config file | `none` | Retention policy; `none`, count, days/weeks/months, or `forever`. |
| `log.audit.compress` | Any config file | `false` | Boolean; applies to rotated audit logs retained by `keep`. |
| `log.audit.events.configuration`, `.security`, `.backup`, `.server` | Any config file | `true` for each | Boolean switches for configuration, security, backup/restore, and server event categories. |
| `log.audit.include_user_agent` | Any config file | `true` | Boolean; controls user-agent inclusion. |
| `log.audit.mask_emails` | Any config file | `true` | Boolean; email addresses are masked in audit data. |
| `log.debug.enabled` | Any config file | `false` | Boolean; debug log is troubleshooting-only. |
| `log.debug.format` | Any config file | `text` | `text` or `json`. |
| `log.{kind}.filename`, `.rotate`, `.keep`, `.compress` | Any config file | `{kind}.log`; inherited rotation/keep defaults except access (monthly) and audit (daily); compress false | File name and log-kind overrides. Rotation supports `never`, daily/weekly/monthly/yearly, size such as `50MB`, or combined rules; retention supports `none`, count, days/weeks/months, or `forever`. |

### AI-agent discovery

The server always serves its generated discovery document at `/.well-known/llms.txt` and `/llms.txt`. These entries cannot be disabled. Set these options in any configuration file:

| Setting | Default | Effect |
|---|---:|---|
| `web.api_contact` | Empty | Public contact value shown for API questions |
| `web.llms.include_endpoints` | `true` | Include endpoint paths discovered from registered API routes; internal metrics, debug, and maintenance routes are excluded |
| `web.llms.include_schemas` | `false` | Include the OpenAPI request and response schema section |
| `web.llms.custom_sections` | `[]` | Append operator-authored Markdown sections to the generated document |

The generated document resolves its base URL for each request, describes the API and its authentication rules, lists the configured rate limit, and includes API and security contact values. It does not advertise internal metrics routes. See [Integrations](integrations.md) for its output and route behavior.

## Contact form and security reports

The contact page is enabled by default and uses the built-in `simple` challenge. It works without JavaScript. External `recaptcha` and `hcaptcha` providers require their site and secret keys. Configure a recipient under `contact.general.email` or the appropriate role-specific contact setting and configure SMTP before expecting message delivery.

The privacy preferences page only displays the CCPA opt-out control when `privacy.data.sold` is `true`. Cookie-consent categories and the CCPA choice stay in browser cookies; they are not included in cross-device preference sync.

Abuse, DMCA, and privacy reports use the public contact form. Security reports are available only through a valid rotating `security_id` advertised by the security contact endpoints. Reports are encrypted before persistence. The server creates the encryption key in `secrets.yml`; configure the security report retention policy in its documented area file. See [Security](security.md) for the reporting workflow.

## Environment variables and precedence

The server reads the following environment variables:

| Variable | Purpose |
|---|---|
| `CONFIG_DIR`, `DATA_DIR`, `CACHE_DIR`, `LOG_DIR`, `BACKUP_DIR` | Runtime directory overrides; matching directory flags take precedence |
| `PID_FILE` | Runtime PID file path; `--pid` takes precedence. PID files remain disabled in containers. |
| `DATABASE_DIR` | Runtime override for the SQLite database directory |
| `NO_COLOR`, `TERM` | Control terminal color and terminal mode |
| `DOMAIN`, `HOSTNAME` | Set or contribute to FQDN resolution; `DOMAIN` has highest priority |
| `MODE`, `DEBUG` | Select application mode and debug behavior; command-line flags take precedence |
| `PORT`, `LISTEN` | First-run listener defaults; `--port` and `--address` take precedence |
| `APPLICATION_NAME`, `APPLICATION_TAGLINE` | First-run application title and description |
| `DATABASE_DRIVER`, `DATABASE_URL` | First-run database connection; the URL scheme selects the driver unless SQLite needs `DATABASE_DRIVER` |
| `CACHE_URL` | First-run cache connection string |
| `I2P_ENABLED` | I2P override; explicit `--i2p` takes precedence |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM_NAME`, `SMTP_FROM_EMAIL`, `SMTP_TLS` | Configure SMTP transport and sender defaults |

In containers, the entrypoint defaults these directory variables to `CONFIG_DIR=/config/gitignore`, `DATA_DIR=/data/gitignore`, `CACHE_DIR=/data/gitignore/cache`, `LOG_DIR=/data/log/gitignore`, `DATABASE_DIR=/data/db/sqlite`, and `BACKUP_DIR=/data/backups/gitignore`. A supplied environment value takes precedence over the entrypoint default; the matching directory flag takes precedence over the environment for supported flags. Outside containers, the database defaults to `{data_dir}/db`; the other directories use the operating-system paths described by the server help and AI.md Part 4.

`PORT` and `LISTEN` override listener settings. `DOMAIN` and `HOSTNAME` contribute to FQDN discovery. SMTP environment variables override matching SMTP configuration values. Configuration files are merged in this order:

1. Embedded defaults
2. `server.yml`
3. `server.d/*.yml` drop-ins in lexical order
4. `secrets.yml`

Supported startup overrides are then applied for the individual settings documented above. For listener settings, the command-line flag wins over its environment variable, which wins over the merged configuration.

Directory variables are read at every startup, with a matching command-line flag taking precedence. `PORT`, `LISTEN`, `APPLICATION_NAME`, `APPLICATION_TAGLINE`, `DATABASE_DRIVER`, `DATABASE_URL`, and `CACHE_URL` seed configuration only on first run; after the connection values are saved, later environment changes do not replace them. Database and cache URLs that contain credentials are stored in `secrets.yml`; credential-free URLs remain in `server.yml`. The database URL scheme selects its driver; `DATABASE_DRIVER` is used when the URL is absent or the database is SQLite.

### I2P eepsite

I2P is enabled by the computed default in containers and disabled by default on bare metal and in VMs. Explicit precedence is `--i2p` / `--i2p=false`, `I2P_ENABLED`, `i2p.enabled` in `server.d/i2p.yml`, then the computed default. The image does not set `I2P_ENABLED`.

```yaml
server:
  i2p:
    enabled: false
    expose: false
    binary: ""
    sam_address: "127.0.0.1:7656"
    virtual_port: 80
    inbound_length: 3
    outbound_length: 3
    inbound_quantity: 5
    outbound_quantity: 5
    signature_type: 7
    bootstrap_timeout: 300
```

When enabled, the app prefers a managed dedicated `i2pd` process and falls back to an existing SAMv3 bridge. It creates a separate loopback backend and persists the destination key under `{data_dir}/i2p/site/`; the `.b32.i2p` address remains stable across restarts. No provider means the eepsite is skipped without preventing the main server from starting. `/server/healthz` reports its enabled state, provider, status, and public address. The address is included in `/api/autodiscover` only when `i2p.expose: true`.

## API version and base URL

`server.api_version` sets the canonical API version segment (`v1` by default). `server.baseurl` or `--baseurl` places the service below a URL prefix, such as `/gitignore`. The root prefix is `/`. Discovery at `/api/autodiscover` reports the effective version and base path.

## Update channel and optional endpoints

`server.update.branch` accepts `stable`, `beta`, or `devel`; `daily`, `rolling`, `dev`, and `development` normalize to `devel`. `defer_days` controls release age for scheduled checks; devel releases ignore the delay. With `auto_install: true`, a process that started as root stages the release as the service user, then applies it during the next root startup after fetching the official checksum again. Supported supervisors restart after staging; OpenRC and SysV leave the update staged until the service is restarted. A process that did not start elevated only reports the available release and records that installation was skipped. Manual `--update yes` remains available to an operator with permission to replace the binary.

`/server/healthz` is always available. The root `/healthz` alias is disabled unless `web.healthz.root.enabled` is true. Metrics use `/server/metrics` and its service-specific Prometheus, Grafana, and Loki routes. Root `/metrics` aliases are enabled by default and can be disabled with `metrics.root.enabled: false`; each service has a separate bearer token in `metrics.auth.tokens.{prometheus,grafana,loki}`. Restrict these internal endpoints to trusted monitoring systems. Language detection follows the request's supported locale and the `lang` preference; the explicit language control is on `/server/preferences`.

Health responses use cached component and dataset checks. Core probes and loaded datasets refresh on a schedule, and relevant data reloads refresh the cache immediately. NVD/CVE health is included as `checks.data_cve_nvd`; `checks.data_trivy_db` appears only when Trivy database support is enabled. Individual dataset states are `ok`, `degraded`, or `error`; the public response contains no paths or error details.
