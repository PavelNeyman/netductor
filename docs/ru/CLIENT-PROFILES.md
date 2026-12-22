**RU** · [EN](../CLIENT-PROFILES.md)

## Профили sing-box (remote JSON, 0.9.804+)

Отдельный remote JSON на режим (не один selector на все политики).

| ID | Кому | Поведение клиента |
|--|--|--|
| `via-s-full` | **По умолчанию всем** | Весь трафик → secondary. RU-split на S. |
| `via-s-local-ru` | Оператор | RU с телефона; остальное → secondary; ads reject. |
| `via-p-full` | Оператор | Всё → core (primary). |
| `via-p-split-server` | Оператор | Всё → core; на **P** только RU → ru-exit→S. |
| `via-p-split-client` | Оператор | Не-RU с телефона; RU → core. |
| `uplink-ab` | Оператор (лаб) | **Только** AB-пути; переключение внутри профиля. |

URL: `/sub/<token>/sing-box.json` (via-s-full), `/sub/<token>/sing-box/<id>.json`.

CLI: `netductor vpn client-profiles` · `netductor vpn client-ads update|status`.

Uplink AB не смешивается с повседневными профилями.

SR Config пока поддерживается параллельно.

**RU** · [EN](../CLIENT-PROFILES.md)

# Клиентские профили

Ссылки VLESS/HY2 и QR из TG / op.  
Имя в fragment — сервис (`nd-secondary`), не обязательно имя пользователя.  
После recover — заново из бота (pbk/sid secondary из `devices.json`).
