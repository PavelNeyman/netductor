**RU** · [EN](../CLIENT-PROFILES.md)

## Профили sing-box (remote JSON, 0.9.804+)

Отдельный remote JSON на режим (не один selector на все политики).

| ID | Кому | Поведение клиента |
|--|--|--|
| `via-s-full` | **По умолчанию всем** | Весь трафик → secondary. RU-split на S. |
| `via-s-local-ru` | Оператор | RU с телефона; остальное → secondary; ads reject. |
| `via-p-split-server` (алиасы: `via-p-full`, `via-p`, `3`, `4a`) | Оператор | Всё → **core**. RU→S только при **`exit_enabled`** (TG Nodes / CLI / Web). |
| `via-p-split-client` | Оператор | Не-RU с телефона; RU → core. |
| `uplink-ab` | Оператор (лаб) | **Только** AB-пути; переключение внутри профиля. |

URL: `/sub/<token>/sing-box.json` (via-s-full), `/sub/<token>/sing-box/<id>.json`.

CLI: `netductor vpn client-profiles` · `netductor vpn client-ads update|status`.

Uplink AB не смешивается с повседневными профилями. Классический список VLESS `/sub/<token>` тоже **без** AB URI — AB только remote JSON `uplink-ab`.

### Контракт генератора (0.9.810+)

| Профиль | Outbounds на клиенте | `route.final` | Selector |
|--|--|--|--|
| `via-s-full` | `secondary`, `direct` | `secondary` | нет |
| `via-s-local-ru` | `secondary`, `direct` (+ RU→direct, ads) | `secondary` | нет |
| `via-p-split-server` (алиас `via-p-full`) | `core`, `direct` | `core` | нет |
| `via-p-split-client` | `core`, `direct` (RU→core) | `direct` | нет |
| `uplink-ab` | только `ab-*` | selector `proxy` | только AB |

Нет secondary/core в endpoints → ошибка генерации (не «всё в direct»).

`via-p-full` — **legacy-алиас** `via-p-split-server`. RU/не-RU на P задаёт **`exit_enabled`**, не второй профиль на телефоне.

**`ru-exit` на primary — глобальный** (если exit target задан): весь трафик на core с RU domain/keyword уходит `ru-exit`→S. Переключателя «на профиль клиента» на P нет.

- exit **выкл** → оба профиля = IP primary;
- exit **вкл** → для RU оба ведут себя как 4a (не-RU — IP primary).

**Вариант C:** один remote **Через Primary** + глобальный **RU-выход**. Без второго UUID.

На P правила exit: **domain_suffix / domain_keyword**, и **`geoip-ru` → ru-exit**, если есть `/var/lib/netductor/geoip-ru.srs` (как на secondary, local file).

**Remote JSON** берёт **один** secondary (preferred/active). Классический VLESS `/sub/<token>` может перечислить несколько online peer; JSON профиля — один egress.

SR Config пока поддерживается параллельно.

**RU** · [EN](../CLIENT-PROFILES.md)

# Клиентские профили

Ссылки VLESS/HY2 и QR из TG / op.  
Имя в fragment — сервис (`nd-secondary`), не обязательно имя пользователя.  
После recover — заново из бота (pbk/sid secondary из `devices.json`).
