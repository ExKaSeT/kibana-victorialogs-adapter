# Регрессия 0cc17bc — итоговый отчёт

**Вердикт: FAIL по исходным проверкам. Ограниченная диагностическая эксплуатация Classic Discover допустима в рамках допуска review-спеки.** Полный штатный локальный набор выполнен; новые функциональные регрессии рабочего кода на стабильных синтетических данных не подтверждены. Остались устаревшие тестовые ожидания, ранее известная несогласованность свежих данных, статические замечания и известные ограничения R11/R23. Продуктивная поставка и расширенная нагрузка требуют отдельного решения после R11.1 и оценки R16/R23.

Контрольная ревизия `0cc17bc8e94746a9e68916393b8de98fe62970b8`, исходное рабочее дерево чистое. Начало 20 декабря 2026 года. Windows, Docker Desktop 27.5.1 (Linux amd64, 12 CPU, 7,752 ГиБ RAM), Go 1.26.11 в контейнере. Один набор за раз. Исходная проверка `git diff --check` успешна.

| Компонент | Конфигурация |
|---|---|
| Elasticsearch 8.19.25 | `sha256:5bfdf4313b9bc05c0d46fe219d6e67710eb0c7654ed6c275167bdf9beefc56f0` |
| Kibana 8.19.25 | `sha256:c6750ac07387a705f0bcb5b351ef2192cf8a66c16ad0080f701dc4181a91480c` |
| VictoriaLogs 1.54.0 | `sha256:ee4e820cac3721f5f5d91641b950c22439593adc4224f9655e5333d5a84c1dfe` |
| Docker Compose | 2.32.4 |
| Playwright | 1.55.1, Chromium из образа `mcr.microsoft.com/playwright:v1.55.1-noble` |
| Adapter image (первая сборка) | manifest `sha256:015963586a01550914d033cb875ebb21c7efff2dec460f14ddbd9939bf4f8bf6`, отдельные Compose-сборки из LF-архива |
| Параметры базового сравнения | Elasticsearch heap 768m, Node Kibana max-old-space-size 2048, адаптер GOMEMLIMIT 1GiB, TTL 5m (1s только в перечисленных targeted-проектах) |

## Ход выполнения

| Этап | Статус |
|---|---|
| A — статический анализ и сборка | FAIL: 9 замечаний golangci-lint и 1 файл goimports. `go vet`, зависимости, Go build, Docker build, gofmt и OpenAPI PASS. |
| B — все Go-пакеты с race и coverage | PASS (11 пакетов, 2 без тестов) |
| C — интеграция VictoriaLogs | PASS — 38 конечных сценариев после отдельного запуска Kibana |
| D — REST | FAIL — 19 штатных ID PASS, 3 дополнительных REST-набора PASS, ingestion-contract FAIL (повторяемость и диагностика R16) |
| E — UI, ES\|QL, сохранность | FAIL по строгим исходным ожиданиям: 55/56 уникальных ID PASS после повторов, оставшийся FAIL классифицирован как устаревшее ожидание |
| F — функциональные оптимизации | FAIL по двум устаревшим REST-раннерам (3 режима), функциональные проверки и диагностика актуального контракта PASS |

Артефакты и журнал команд находятся в [var/compatibility/regression-0cc17bc](../../var/compatibility/regression-0cc17bc/). Используется архив контрольной ревизии для Go, чтобы исключить вложенные игнорируемые исторические копии Go-пакетов из `./...`.

## План и инвентаризация

- Go: все пакеты `./...`, семь файлов интеграционных тестов с `integration` в `tests/integration/`. `TestKibanaStack` дополнительно требует переменных `KIBANA_TEST_URL` и `ADAPTER_TEST_URL`.
- REST: штатный `rest`, отдельно `P0-ES-MULTI`, `TENANT-MSEARCH`, stream-fields REST и функциональные проверки virtual keyword/Top values.
- UI: `starter`, `DASH-SAVED-SEARCH-STARTER`, `P1-DASH-PANEL-TIME`, `DISC-FILTER-EDITOR-MESSAGES`, `DISC-SIDEBAR-MULTI-FIELD`, `DISC-SIDEBAR-INFERRED-MULTI-FIELD`, `DISC-STREAM-FIELDS`, профиль ES|QL (`P1-ESQL-FILTER`, `P1-DISC-ESQL`, `DISC-ESQL-HISTOGRAM-TIME-PARAMS`, `DISC-ESQL-PAGINATION`), `restart-stack.mjs`.
- Оптимизации: существующие Go-регрессии, функциональные проверки дедлайнов, регистра, страницы, выборки и виртуальных полей. R09/R10/R11/R16/R23 — без полного повторения тяжёлых исследований.
- Внешние наборы: оригинальный Kibana FTR, upstream inventory закреплённых исходников, версия matrix и ручной smoke.
- Compose: base, abc, deadlines, esql, multi-tenant, r09/r10/r11/r16/r23, restart, stream-fields, traffic, kibana-matrix, test. В Git не обнаружены GitHub/GitLab CI-конфигурации.

Готовность к реальному стенду оценивается ниже с учётом R11/R16/R23 и фактического результата каждого нового отказа.

## Статические замечания

- Форматирование: первый `gofmt` перечислил все файлы. Причина — `core.autocrlf=true` при создании архива на Windows. Повтор с `git -c core.autocrlf=false archive` не перечислил файлов. Логи `a-format.log`, `a-format-lf.log`. Классификация 6, проблема окружения.
- `goimports -l .` (v0.54.0, проект не фиксирует отдельную версию GoImports) перечислил `internal/proxy/openapi.go`. Код 0 у `goimports -l` сам по себе не означает чистоту. Приоритет P3, влияет на форматирование исходника, влияние на Discover не обнаружено. Требуется уточнить конкретный diff до исправления.
- Первоначальный запуск golangci-lint и GoImports был невозможен из чистого образа Go (нет бинарников). Повтор выполнен с существующей закреплённой версией golangci-lint `v2.12.2` и GoImports через `go run`. Первичный OpenAPI lint остановился с ENOENT для каталога `%APPDATA%/npm`; повтор использует каталог npm под артефактами.

OpenAPI: `@redocly/cli@2.97.0` запустился и вернул код 0 с 107 предупреждениями, включая неоднозначные пути, отсутствие operationId, 4XX и лицензии. Версия Node 20.9.0 ниже указанной CLI 22.13.0; результат зафиксирован вместе с предупреждением об окружении. [Лог](../../var/compatibility/regression-0cc17bc/a-openapi-retry.log).

### golangci-lint: 9 замечаний

Команда `golangci-lint run ./...` из закреплённого контейнера `golangci/golangci-lint:v2.12.2`, код 1. Ожидание — 0 замечаний. [Полный лог](../../var/compatibility/regression-0cc17bc/a-lint-retry.log). Все отмеченные строки присутствовали до контрольной ревизии по `git blame`. Дополнительно на отдельном чистом архиве родительской ревизии `2d47f65` тот же линтер за 29,178 с получил тот же набор девяти замечаний (файл, строка, столбец, сообщение). Это подтверждено автоматическим сравнением списков. Категория 2 для всех девяти статических замечаний, P3, функциональный эффект на Classic Discover не подтверждён. [Лог родительской ревизии](../../var/compatibility/regression-0cc17bc/parent-lint.log).

| Место | Фактическое замечание и происхождение | Предлагаемое исправление после ревью |
|---|---|---|
| `internal/backend/backend_test.go:26,91` | `errcheck`, проигнорирован результат `w.Write`, `7497a5c` | Явно обработать результат записи в тестах |
| `internal/proxy/log_page.go:88` | ST1005, заглавная буква, `5bd064d` | Проверить контракт сообщения об ошибке перед изменением текста |
| `internal/proxy/log_time_page.go:23,26,30` | ST1005, пунктуация, `98df536` | Сохранить публичные сообщения об ограничениях сортировки/пагинации, рассмотреть точечное исключение lint для контрактных строк |
| `internal/proxy/search_audit_test.go:29` | ST1013, 503, `9e4a7c8` | Использовать `http.StatusServiceUnavailable` в тесте |
| `internal/query/datebound.go:14` | SA4006, начальное значение bound не читается, `5bd064d` | Убрать лишнюю инициализацию при сохранении семантики временных границ |
| `internal/proxy/esql_where.go:16` | unused, `translateESQLWhere`, строка из `719080b` | Проверить отсутствие вызывающих мест и удалить неиспользуемую функцию |

`goimports` замечание в `internal/proxy/openapi.go:6` — требуется явный alias `adapter "example.com/kibana-victorialogs-adapter"`, строка локального импорта с `5bd064d`; P3, правка импортов рабочего кода. Повторный `goimports@v0.54.0 -d internal/proxy/openapi.go` подтвердил единственное изменение. [Diff](../../var/compatibility/regression-0cc17bc/a-goimports-diff.log). `go mod tidy -diff` также PASS, изменений зависимостей не требуется.

## B — модульные тесты

`go test -p 1 -count=1 -cover -race -json ./...`, 73,697 с с подготовкой контейнера и зависимостей. Код 0. 266 верхнеуровневых тестов, 824 конечных сценария (родительские тесты с дочерними не считаются повторно), всего 896 завершений тестов и подтестов. Все PASS, случаев SKIP среди тестов нет. Race, panic, deadlock и зависаний не наблюдалось. [JSON-журнал](../../var/compatibility/regression-0cc17bc/b-unit.log).

| Пакет | Статус | Покрытие | Секунды |
|---|---|---:|---:|
| корень | SKIP — no test files | — | — |
| cmd/proxy | PASS | 0,0% | 3,098 |
| internal/backend | PASS | 84,0% | 1,982 |
| internal/cache | PASS | 92,6% | 1,014 |
| internal/config | PASS | 94,5% | 1,014 |
| internal/logfields | SKIP — no test files | — | — |
| internal/metadata | PASS | 72,3% | 1,015 |
| internal/metrics | PASS | 66,7% | 1,018 |
| internal/proxy | PASS | 80,1% | 5,059 |
| internal/query | PASS | 81,7% | 1,170 |
| internal/response | PASS | 73,4% | 1,132 |
| internal/savedobjects | PASS | 76,3% | 1,219 |
| internal/tenant | PASS | 52,6% | 1,009 |

## C — интеграция Go

- `docker compose -p kvl-reg-0cc17bc-integration -f docker/docker-compose.test.yml up -d victorialogs`, затем `go test -p 1 -count=1 -v -tags=integration ./tests/integration/...`. Backend доступен внутри сети через `PROXY_VL_URL=http://victorialogs:9428`. Код 0. 39,382 с вместе с контейнером и подготовкой, тестовый пакет 15,184 с. 36 конечных проверок PASS и один SKIP — `TestKibanaStack` из-за отсутствия `KIBANA_TEST_URL`. Других пропусков нет, live VictoriaLogs действительно использовалась.
- Отдельный проект `kvl-reg-0cc17bc-integration-kibana`, матричный Compose, Kibana 8.19.25, `go test -p 1 -count=1 -v -tags=integration ./tests/integration/... -run '^TestKibanaStack$'`. Код 0, пакет 6,955 с, 31,259 с с контейнером. Обе дочерние проверки (фильтр и панельные агрегации, data view и dashboard) PASS. Первоначальный SKIP не заменяет запись отдельного запуска. Всего 38 уникальных конечных интеграционных проверок PASS.
- Оба проекта успешно завершены с `down -v`. [VictoriaLogs](../../var/compatibility/regression-0cc17bc/c-integration.log) · [KibanaStack](../../var/compatibility/regression-0cc17bc/c-kibana-check.log).

## D — REST

Общий `rest` в чистом проекте `kvl-reg-0cc17bc-rest`, 68,207 с. Все 17 ID PASS (включая `ES-KQL-REST`, проверяющий только Elasticsearch), кандидат прошёл все 16 применимых сравнений. Compose `down -v` успешен. Снимок после тестов: Elasticsearch 1,396 ГиБ, VictoriaLogs 24,74 МиБ, адаптер 10,87 МиБ. [Отчёт раннера](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/2026-12-20T08-54-31.628Z/coverage-report.json) · [Сводка](../../var/compatibility/regression-0cc17bc/comparison-summary.md).

| Отдельный набор | Итог | Время проверки |
|---|---|---:|
| `P0-ES-MULTI` | PASS | 20,755 с |
| `TENANT-MSEARCH` | PASS | 20,128 с |
| `stream-fields-rest.mjs --rest` | PASS | 14,604 с |
| `stream-fields-rest.mjs --tenants` | PASS | 8,914 с |
| `keyword-rewrite-rest.mjs --rest-only` | PASS | 15,686 с |
| `stream-fields-rest.mjs --ingestion-contract` | FAIL ×3, диагностический контроль PASS | 2,717 / 2,715 / 2,724 с |

### FAIL — ingestion-contract, видимость свежих событий R16

Команда: `docker compose -p kvl-reg-0cc17bc-stream-ingestion -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml -f docker/docker-compose.compatibility-stream-fields.yml run -T --no-deps --build --rm --entrypoint node checks /tests/stream-fields-rest.mjs --ingestion-contract`.

При начальном запуске и двух независимых повторах на чистых проектах отсутствовал ID `legacy` в адаптере с выключенными stream fields, ожидались `current, legacy` и total 2. Получен `current`, total 1. Включённый адаптер штатно возвращал `current`, total 1. Оба адаптера построены из данной ревизии. Запросы контрольного адаптера `"app":="KEK"` и `"app":="KEK" | stats count() as count` вернули по одной строке. Перед этим тест уже подтвердил проекцию ID обеих строк по `fixture` и count 2.

Минимальный сценарий задан в `tests/compatibility/stream-fields-measure.mjs:96–132`: две строки на расстоянии 1 мс, у первой `app` в `_stream_fields`, у второй только `fixture`. Тест ждёт count и проверяет спроецированные поля (строки 103–112), затем отправляет поиск без сортировки с точным `app.keyword` и временем (строки 114–128). Третья попытка сохранила стенд для непосредственной диагностики с неизменными данными: тот же точный LogsQL без fixture, обычный count и адаптер без stream fields вернули обе строки/total 2; через 1 и 3 с результат сохранился. Адаптер с stream fields во всех диагностических наблюдениях возвращал одну штатную строку/total 1.

Классификация 5 (синхронизация теста) с известным ограничением 4 (R16, временная несогласованность видимости VictoriaLogs), P2. Прямой raw-ответ в момент первого FAIL ещё не снят, поэтому точная внутренняя ветка VictoriaLogs не установлена. Функциональный эффект — непосредственно после записи Discover может временно получить меньше документов и пониженный total. Исправление тестовой подготовки после ревью — ожидать полную сырую выдачу, selector и обычный count по фактическим запросам обработчика до проверки контракта; отдельно сохранять проверку свежести R16. Рабочий алгоритм stream selector не требует изменения по данному наблюдению, upstream-согласованность остаётся открытой. [Первая ошибка](../../var/compatibility/regression-0cc17bc/stream-ingestion-checks.log) · [Повтор](../../var/compatibility/regression-0cc17bc/stream-ingestion-retry-checks.log) · [Диагностика](../../var/compatibility/regression-0cc17bc/stream-ingestion-diagnostic-diagnostics.log).

## E — сравнение UI

Общий `starter` с TTL 5m завершился за 650,275 с, exit 1. 43 сценария (39 PASS, 2 BLOCKED на подготовке, 1 candidate FAIL, 1 baseline FAIL). 17 сценариев REST повторены в `starter` и отдельно в D, в статистике уникальных ID учитываются однократно. Стенд остановлен. В ходе работы UI-пара занимала около 4,9 ГиБ с проверочным контейнером, CPU проверочного контейнера около 300%, свободно 19 ГиБ из 47 ГиБ overlay. [Отчёт, ошибки и traces](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/2026-12-20T09-00-41.399Z/coverage-report.json).

### Начальные отклонения starter

| Сценарий | Факт, ожидаемое поведение | Первичная классификация и проверка |
|---|---|---|
| `P1-DASH-SEARCH-BY-VALUE` | baseline: после unlink не появилась видимая строка таблицы в 30 с, candidate PASS. Clone и первоначальные строки эталона прошли. `dashboard-search-by-value.mjs:77`, сохранены выполненные bsearch. | P2, категория 5/7, вероятный UI timeout. Аналогичный сбой кандидата уже наблюдался в контроле `24443cf` и исчез на повторе. Нужен изолированный повтор с 5m. |
| `DISC-KQL-BASIC`, `DISC-KQL-EXISTS` | baseline PASS, candidate setup-error `searchable date_field`. Ожидалось обнаружение нового поля в `_field_caps`. `fixture.mjs:257–279`, `kql-classic.mjs:77`. | P2, категория 5, вероятна известная несовместимость 70-секундного ожидания фикстуры с TTL 5m (`internal/config/config.go:20`, `internal/cache/field_cache.go:144`). Повтор с TTL 1s в чистых проектах согласно TESTING.md. |
| `DISC-KQL-MATCH` | baseline `text_field: Bar` → `doc-1`, total 1; кандидат → ID `[]`, total 0. `kql-corpus.mjs:44–55`, `kql-classic.mjs:47–58`, `discover.mjs:156`. | P3, категория 3 — upstream ожидание нечувствительного к регистру текста. `match.go:29–44,108–118,152–163` формирует case-sensitive LogsQL. Вариант D принят, поэтому необходимо отдельное ожидаемое значение кандидата, сохранив ожидание Elasticsearch. Повтор и анализ остальных выражений ещё необходимы. |

### Изолированные UI-кейсы

| ID | TTL | Итог |
|---|---|---|
| `DISC-FILTER-EDITOR-MESSAGES` | 5m | BLOCKED, baseline PASS, candidate setup-error `searchable event_id as text`, фактически undefined; `fixture.mjs:261`, требуется повтор 1s |
| `DISC-SIDEBAR-MULTI-FIELD` | 5m | PASS |
| `DISC-SIDEBAR-INFERRED-MULTI-FIELD` | 1s | PASS |
| `DISC-STREAM-FIELDS` | 1s | **PASS, baseline и candidate, 84,397 с** |

Для всех четырёх случаев использовался traffic override, stream case дополнительно использовал stream-fields override. Парное сравнение `DISC-STREAM-FIELDS` на контрольной ревизии подтверждено, включая обычное и виртуальное keyword-поле, editor, sidebar, KQL, histogram, Load more и фактические backend-запросы. [Отчёт](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/2026-12-20T09-15-40.531Z/coverage-report.json).

| Остальные изолированные ID | Эталон | Кандидат |
|---|---|---|
| `P1-DASH-PANEL-TIME` | PASS | PASS |
| `DASH-SAVED-SEARCH-STARTER` | PASS | PASS |
| `P1-ESQL-FILTER` | PASS | PASS |
| `P1-DISC-ESQL` | PASS | PASS |
| `DISC-ESQL-HISTOGRAM-TIME-PARAMS` | PASS | PASS |
| `DISC-ESQL-PAGINATION` | PASS | PASS |
| `SAVED-OBJECTS-BEFORE-RESTART` | PASS | PASS |
| `SAVED-OBJECTS-AFTER-RESTART` | PASS | PASS |

`restart-stack.mjs` выполнил обе фазы за 82,026 с, project `kvl-restart-689c9b9a`, код 0. Пересозданы Elasticsearch и адаптер с прежними named volumes, перезапущены обе Kibana. Скрипт остановил стенд, сохранив volumes для инспекции. [Лог](../../var/compatibility/regression-0cc17bc/e-restart.log).

Всего 56 уникальных штатных ID и 74 попытки до диагностических повторов. 51 ID PASS, 2 функциональных FAIL (один baseline), 3 BLOCKED на подготовке. Сценарий `ES-KQL-REST` reference-only. [Полная таблица попыток](../../var/compatibility/regression-0cc17bc/comparison-summary.md).

### Изолированные повторы отклонений

| ID | Первичный результат | Повтор (чистый проект) | Итог диагностики |
|---|---|---|---|
| `P1-DASH-SEARCH-BY-VALUE` | baseline FAIL | PASS/PASS, 54,132 с, TTL 5m | Категория 5, UI-синхронизация, P2. Изменять рабочий код на основе данного отказа не требуется. В тесте исследовать ожидание повторной загрузки панели после unlink. |
| `DISC-KQL-BASIC` | candidate BLOCKED | PASS/PASS, 50,919 с, TTL 1s | Категория 5, TTL фикстуры, P2 |
| `DISC-KQL-EXISTS` | candidate BLOCKED | PASS/PASS, 43,023 с, TTL 1s | Категория 5, TTL фикстуры, P2 |
| `DISC-FILTER-EDITOR-MESSAGES` | candidate BLOCKED | PASS/PASS, 80,430 с, TTL 1s + traffic | Категория 5, TTL фикстуры, P2 |
| `DISC-KQL-MATCH` | candidate FAIL | baseline PASS/candidate FAIL, 63,157 с, TTL 5m | Категория 3, вариант D. `git blame`: ожидание `Bar` из `5bd064d`, трансляция без `i()` из `9e4a7c8`. |

Три BLOCKED устраняются тестовой конфигурацией, соответствующей уже документированному правилу для полей, добавленных после первого прогрева. Сокращённый TTL применён только во временном override. Эффект в реальном Discover — новые поля могут появляться в списке с задержкой в пределах политики кеша. Рекомендуется автоматизировать профиль подготовки с фиксированным тестовым TTL, сохранив отдельный тест штатного кеша на 5m. Все результаты, включая первоначальные, сохранены; 79 попыток, 56 уникальных ID, 55 в итоге PASS и один повторяемый FAIL по старому ожиданию.

Поскольку штатный `DISC-KQL-MATCH` прерывает выполнение на `text_field: Bar`, оставшиеся 21 выражение исполнены на кандидате по одному через исходный `classicKqlCase('20', [expression])` и прежние ожидания в отдельном временном диагностическом скрипте, 121,2 с, exit 0. Все 21 PASS, в том числе `text_field: Bar*` (действующие правила для шаблонов сохранены, `query_string.go:33–38`), integer, double, keyword, date и `_id`. Эталон прошёл целый штатный сценарий обоих запусков. Таким образом единственное расхождение внутри кейса — регистр в `match`, согласованное изменение D. [Лог](../../var/compatibility/regression-0cc17bc/match-diagnose-checks.log) · [Наблюдения](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/kql-match-diagnose.json).

## F — функциональные регрессии оптимизаций

В модульном прогоне с race detector и в живой интеграции уже покрыты следующие элементы review-спеки. Повторный запуск тех же тестов не входит в счётчик уникальных сценариев.

| ID | Проверенное поведение | Результат |
|---|---|---|
| R01, R08, R15 | `TestLegacyScrollRejected`, `TestLegacyScrollMSearchIsolation` | PASS |
| R02 | `TestUserQueryPipelineRejectedBeforeSearch`, `TestUserQueryPipelineMSearchIsolation`, live `TestVictoriaLogsUserQueryPipelinePolicy` | PASS |
| R03 | `TestDiscoverHistogramTotal`, `TestDiscoverHistogramRejectsCorruptRows`, `TestDiscoverHistogramPreservesExactNumericCount` и `CLASSIC-HISTOGRAM` | PASS |
| R04 | `TestColdSearchBudgetSharesFieldLoad`, `TestWarmSearchCompletesDuringFieldRefresh` | PASS |
| R05 | `TestVLDiagnosticTimeBound`, `TestVLDiagnosticClassification`, `TestSearchStalledDiagnosticStopsPlan` | PASS |
| R06 | `TestSearchBudgetAfterLastStep`, `TestSearchBudgetAfterLastAggregation`, `TestSearchCancellationAfterLastAggregation`, `TestSearchBudgetGlobalBatch` | PASS |
| R07 | `TestUnsortedSearchBuffered` и смежные проверки завершения | PASS |
| R09 | `TestTranslateFilterOperationPriorities`, `TestTranslateFilterPlan` | PASS, исследование не повторялось |
| R10 | Функциональное покрытие варианта D; эксперимент A/B/C/D не повторялся | PASS в Go, UI `DISC-KQL-MATCH` использует прежнее ожидание |
| R11 | Unit и сроки/отмена; реальное серверное исследование не повторялось | PASS в Go, исторический FAIL сохраняется |
| R12, R13, R14 | Bool-план и трансляция `TestTranslateFilterPlan`; отдельное исследование аллокаций R13/R14 | PASS функционально, микробенчмарки NOT RUN |
| R16 | Стабильные UI страницы и свежесть ingestion-contract | PASS на стабильных данных; FAIL сразу после записи, см. D |
| R17 | `TestUserFilterSafety`, `TestUserTopHitsFilterSafety`, live `TestVictoriaLogsSafeDSLFilters`, `TestVictoriaLogsCompositeMetricAfterFieldNames` | PASS |
| R18 | `TestIndexListTenantRouting`, `TestIndexListMSearchIsolation`, live `TestVictoriaLogsIndexListTenantIsolation`, `TENANT-MSEARCH` | PASS |
| R19 | `TestColdMetadataFailure`, `TestColdSearchBudgetSharesFieldLoad` | PASS |
| R20 | `TestLogTotalWireContract` | PASS |
| R21 | `TestLogAggregationParseBeforeColdMetadata` и R03 | PASS |
| R22 | `TestLeafHistogramPipelinePreservesBuckets`, `TestNestedPipelineCancellation` | PASS функционально |
| R23 | `TestDiscoverTimePageKeepsMillisecondTies`, Load more в обоих направлениях | PASS для различных полных ключей; известные совпадающие ключи остаются открытым ограничением. Матрица R23 намеренно не повторена |

Дополнительно выполнены штатные focused-раннеры после изолированных UI-повторов. R11.1 остаётся проверкой реального стенда. Полного нагрузочного прогона и тяжёлых исследований не проводилось.

### Результаты focused-раннеров

- `discover-deadlines.mjs` с deadlines override — PASS, 97,762 с. Подставленные timeout и hold вернули штатный HTTP 500, задержки 3 и 477 мс. В UI ровно одна гистограмма при отказе и при ручном восстановлении, новых вызовов после закрытия вкладки 0, отмена 1, active 0. Естественный запрос получил HTTP 503 от VictoriaLogs за 30 855 мс, UI отразил timeout за 33 828 мс. Это функциональный контроль 30-секундного ограничения, историческое исследование R11 реального прекращения вычислений после отмены не заменяет. [Лог](../../var/compatibility/regression-0cc17bc/deadlines-checks.log).
- `discover-case-perf.mjs` с traffic override — PASS, все десять проверок положительных и отрицательных условий, включая кириллицу, пунктуацию, длинные значения, AND/OR, префикс, wildcard и свободный поиск. Программа также выполнила свои ограниченные последовательные измерения на синтетической фикстуре. [Лог](../../var/compatibility/regression-0cc17bc/case-correctness-checks.log).
- `discover-top-values-rest.mjs --candidate-only` — FAIL, категория 3 (R20), P3. `tests/compatibility/discover-top-values-rest.mjs:34–40,83` отправляет `track_total_hits:false`, но требует `hits.total:{value:0,relation:"eq"}`. Получен HTTP 200 и hits без total, как предписывает `internal/proxy/logquery.go:384–395`; все записанные агрегации совпали с ожиданием, ровно один upstream-запрос `sort ... limit 5000 | stats by (sample_component) ...`, 14 строк. Следует обновить только форму ожидания в старом тесте, сохранив независимые проверки bucket, sample_count и запросов. [Исходный FAIL](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/2026-12-20T09-34-31.682Z/discover-top-values-rest.json).
- `discover-page-perf.mjs` и `discover-page-perf.mjs --old-new` с traffic override и историческим образом `d1eb12a` — FAIL в обоих направлениях, категория 3 (R20), P3. `discover-page-perf-fixture.mjs:94–98` задаёт `track_total_hits:false`; `discover-page-perf.mjs:86–90,151–154` требует старый total равный размеру страницы и равенство со старой формой ответа. Получено отсутствие total. Для всех 24 записанных candidate samples (2 направления, 2 окна 2 001/24 001 строк, первая/следующая страница, 3 повтора) независимо сверены все ID, полные sort и отсутствие точного count. Состав и порядок совпали с эталонной старой выдачей и прямым чтением VL. Чтение ограничено 26 строками первой и 27 следующей страницы в каждом окне, при пороге 52. Штатный runner оборвался до `verifyContracts`, поэтому эти дополнительные проверки выполняются отдельной диагностикой с актуальным контрактом. Рекомендуется актуализировать ожидания total в двух ветках старого сценария, не меняя проверки порядка, полного набора и трафика. [DESC](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/2026-12-20T09-34-52.083Z/discover-page-performance.json) · [ASC](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/2026-12-20T09-35-16.803Z/discover-page-performance.json).

Исходные FAIL сохранены. Отдельная проверка `check-captured-contracts.cjs` читает сохранённые результаты и подтверждает функциональные данные с принятым контрактом R20, не исполняя изменённую версию штатных тестов. [Диагностический JSON](../../var/compatibility/regression-0cc17bc/captured-contract-diagnostics.json).

- Дополнительный диагностический прогон `page-contract-diagnose.mjs` (14,447 с, PASS) использовал исходные функции создания обычной и tied-фикстур. 31 запрос кандидата и 15 запросов Elasticsearch прошли на обоих backend. Все 15 уникальных ID tied-фикстуры получены ровно по одному разу в обоих направлениях. `from` и `collapse` отклонены HTTP 400 `unsupported_feature` без поисковых обращений. На `_search`, `_async_search`, `_msearch` проверены формы ответа при отключённом подсчёте (поле отсутствует и integer −1), точный total 2 001, `size:0`, первая и следующая страницы без пересечений, отсутствие точного count при выключенном подсчёте и бакеты гистограммы. Эти данные закрывают диагностику прерванных старых page-тестов в пределах текущего контракта. Эталонные ожидания соблюдены. [Лог](../../var/compatibility/regression-0cc17bc/page-contract-diagnose-checks.log) · [Запросы/ответы](../../var/compatibility/regression-0cc17bc/source-lf/var/compatibility/page-contract-diagnose.json).
- `DISC-GRID-LOAD-MORE`, `DISC-GRID-LOAD-MORE-OLD-NEW`, `CLASSIC-HISTOGRAM` с traffic override — все PASS/PASS, проверена ограниченная выдача и гистограмма при инструментировании, эти три ID уже учтены в общем сравнительном наборе.
- Локальный `inventory.test.mjs`: `npm ci && node --test --test-concurrency=1 inventory.test.mjs` в изолированной копии, PASS 3 из 3, SKIP 0. [Лог](../../var/compatibility/regression-0cc17bc/inventory-unit.log).
- `stream-fields-rest.mjs --performance` — PASS, 2,886 с. В трёх последовательных сравнениях оба фильтра получили одинаковые 64 ID и точный count. Селектор обработал 1 блок/64 строки против 96 блоков/6 144 строк обычной формы. [Лог](../../var/compatibility/regression-0cc17bc/stream-bound-checks.log).
- `scripts/kibana-matrix.sh` через Git Bash, отдельный проект, штатная строка 8.19.25=8.19.25 — PASS, 22,626 с. Kibana доступна, версия адаптера 8.19.25, `_search` HTTP 200. [Лог](../../var/compatibility/regression-0cc17bc/matrix-shell.log).

## Сводка и уникальные сценарии

| Группа | PASS | FAIL | SKIP | BLOCKED | NOT RUN |
|---|---:|---:|---:|---:|---:|
| Go unit, конечные тесты | 824 | 0 | 0 | 0 | 0 |
| Go интеграция, конечные тесты после запуска Kibana | 38 | 0 | 0 | 0 | 0 |
| Штатные сравнительные ID (REST/UI/ES\|QL/restart) после повторов | 55 | 1 | 0 | 0 | 0 |
| Все попытки штатных сравнительных ID, включая повторы | 76 | 3 | 0 | 3 | 0 |
| Дополнительные REST/functional/smoke modes | 7 | 4 | 0 | 0 | 0 |
| Inventory unit | 3 | 0 | 0 | 0 | 0 |
| Пакеты Go без собственных тестов | 0 | 0 | 2 | 0 | 0 |
| Внешние оригинальные тестовые наборы и полный upstream inventory | 0 | 0 | 0 | 2 | 0 |

Итого 921 уникальная именованная проверка/ID (824 unit leaf + 38 integration leaf + 56 сравнительных ID + 3 inventory unit). Дополнительно 11 самостоятельных режимов runner/smoke (7 PASS, 4 FAIL), перечисленных в D/F, включая два разных направления страницы. Не складываем режимы с их внутренними проверками и не считаем повторные запуски ID как новые сценарии. Из 82 попыток 6 исходных отклонений (3 FAIL, 3 BLOCKED); четыре первоначально неуспешных ID прошли на повторах, `DISC-KQL-MATCH` остался единственным FAIL в зарегистрированном каталоге. Временная диагностика 21 выражения, 24 сохранённых page samples и 46 запросов отдельных контрактов относится к уже проверенным сценариям и подтверждает функциональные данные, не заменяя их исходные статусы.

20 REST ID, включая один reference-only и один ES|QL REST, и 36 UI ID охвачены полностью. Все REST ID PASS; в UI 35 PASS после повторов, один FAIL старого ожидания. [Таблица всех 82 попыток и ссылки на JSON](../../var/compatibility/regression-0cc17bc/comparison-summary.md) · [Машиночитаемые исходные ошибки](../../var/compatibility/regression-0cc17bc/comparison-failures.json) · [Журнал команд, параметры и длительность](../../var/compatibility/regression-0cc17bc/journal.jsonl).

## Первопричины и влияние на Classic Discover

| Первопричина | Затронутые результаты | Класс | Приоритет |
|---|---|---|---|
| Прежнее ожидание insensitive `match` после D | `DISC-KQL-MATCH`, только `text_field: Bar` | 3 | P3 |
| Прежний wire-contract total после R20 | Top values REST и page REST в двух направлениях | 3 | P3 |
| Ожидание метаданных фикстуры 70 с при TTL 5m | BASIC, EXISTS, FILTER-EDITOR-MESSAGES | 5 | P2 |
| UI timeout после unlink эталонной dashboard-панели | P1-DASH-SEARCH-BY-VALUE, повтор PASS | 5 | P2 |
| Временная видимость свежих данных | ingestion-contract, FAIL ×3, после стабилизации PASS; связанные риски R16 | 5/4 | P2 |
| Уже существовавшие статические замечания | 9 golangci-lint, 1 goimports | 2 | P3 |
| Windows/npm окружение | CRLF-архив, отсутствие бинарников, npm ENOENT, первоначальные команды | 6 | P3, устранено для прогона |

**Критические новые регрессии Classic Discover (P0/P1): не подтверждены.** Проверены обе сортировки, гистограмма и точный total, пагинация и Load more, editor positive/negative, KQL, документы, sidebar, dashboard и сохранение состояния. Установленная совместимость для стабильных уникальных ключей не даёт гарантии полной выдачи в условиях R16/R23.

### Устаревшие тесты

1. `tests/compatibility/kql-classic.mjs`/`kql-corpus.mjs`, candidate `DISC-KQL-MATCH` для `text_field: Bar`. Ожидание эталона сохраняется; отдельное согласованное ожидание кандидата — ноль.
2. `tests/compatibility/discover-top-values-rest.mjs:83`, ожидание отсутствующего total при `track_total_hits:false`.
3. `tests/compatibility/discover-page-perf.mjs:90,154,236–239`, сравнение прежнего total с историческим образом. Актуализировать форму total, сохранив сравнение документов, курсоров, сортировки и трафика. Все три старых теста остались без изменения.

### Ранее известные ограничения и новые наблюдения

- **R11 (P1):** продолжение вычисления VictoriaLogs после отмены. Текущий focused deadline PASS удостоверяет клиентский контракт, прекращение HTTP-ожидания и один запуск. Фактическое освобождение серверных вычислений типичной тяжёлой гистограммы требует R11.1. [R11](R11-RESULTS.md).
- **R16 (P2):** новое подтверждение временного эффекта на текущей ревизии в ingestion-contract. На стабильных данных и после стабилизации недостающая строка появляется. Сохраняется риск несогласованности полного чтения, проекции и подсчёта сразу после записи либо при смене выборки между страницами. [R16](R16-RESULTS.md).
- **R23 (P2, условно P1 при массовости):** два идентичных экземпляра с одинаковым полным ключом могут быть потеряны на границе search_after. Функциональные проверки с уникальными идентификаторами и совпадающим временем прошли, эксперимент с идентичными ключами не повторялся. [R23](R23-RESULTS.md).
- Согласованные отказ от Legacy Scroll, удаление streaming, запрет пользовательских LogsQL pipelines, отказ поиска по разным тенантам, семантика пустой строки и отсутствие total при отключённом подсчёте проверены по текущим контрактам. Новых дефектов рабочего кода по этим контрактам не подтверждено.

## Приоритетный план после ревью

| Приоритет | Работа | Что менять |
|---|---|---|
| P1 | Ограниченный реальный стенд R11.1, серверное время и CPU после cancel/timeout | Сценарий испытаний; необходимость правки продукта/upstream зависит от результата |
| P2 | Проверить R16 на свежих данных и обеспечить правильный барьер видимости synthetic fixtures | Тестовая подготовка; upstream VictoriaLogs по подтверждённой серверной причине |
| P2 | Оценить частоту совпадающих полных sort-ключей по R23, согласовать гарантию уникальности ID или совместимое решение курсора при требовании полноты | Рабочий алгоритм/тракт ingestion после определения реальной распространённости; при массовости повысить приоритет |
| P2 | TTL-профили и ожидание видимости dashboard после unlink | Тесты и запуск, без изменения постоянных настроек продукта |
| P3 | Актуализировать три устаревших теста под D/R20, сохраняя исходные эталонные утверждения | Только тестовые ожидания кандидата и проверка исторического пути |
| P3 | Устранить 9 lint и один import alias, отдельно проверить API warnings | Рабочий код, тесты и API-документация с учётом контрактных текстов |

Для первого ограниченного диагностического выхода на реальный стенд новых обязательных исправлений рабочего кода по проведённому локальному прогону не выявлено. Для воспроизводимого приёмочного gate необходимо после ревью устранить устаревшие ожидания и синхронизацию тестов, сохранив изначальные FAIL в истории. Для продуктивной поставки или гарантированной полной пагинации необходимо отдельно закрыть применимые риски R11/R16/R23, особенно R23 при наличии одинаковых полных ключей. Измерения на реальном стенде должны использовать обезличенные данные в отчётах.

## Невыполненные проверки и причины

| Набор | Статус | Причина |
|---|---|---|
| Оригинальный Kibana FTR Discover/Scout и оригинальный Elasticsearch upstream runner | BLOCKED | Закреплённые checkouts/архивы исходников отсутствуют в доступных каталогах проекта. Для Kibana FTR требуются Linux checkout с Git metadata, Node 24.22.1, pnpm 12.4.2 и штатные архивы. Запуск существующего портированного Playwright каталога выполнен. |
| `run.mjs inventory <kibana> <elasticsearch>` | BLOCKED | В рабочем пространстве не найдены закреплённые исходники/архивы обоих upstream; локальные три теста парсера inventory прошли. Исторические каталоги inventory есть, новый upstream-каталог не пересобирался. |
| Полные R09/R10/R11/R16/R23 и A/B/C/D исследовательские сценарии | NOT RUN | Намеренно исключены по заданию, функциональные проверки отражены в F; локализованная диагностика ingestion R16 исполнена. |
| R11.1 | NOT RUN | Перенесён на реальный стенд по review-спеке. |
| `discover-filter-perf.mjs`, нагрузочные сценарии, полные измерения R13/R14/R22 | NOT RUN | Исследовательские/нагрузочные замеры вне объёма этого прогона. |
| `pr` как отдельный набор | NOT RUN | Все три ID исполнены в полном `starter`; повтор не нужен для уникального охвата. |
| Дополнительные версии матрицы Kibana и неперенесённые исторические UI-сценарии | NOT RUN | Целевая закреплённая версия 8.19.25. Штатный matrix smoke пройден; другие версии и отложенные профили не входят в её установленный ряд. |

## Состояние дерева и ресурсов

Все созданные тестовые Compose-проекты `kvl-reg-0cc17bc-*` завершены `down -v`. Штатный restart-проект остановлен и сохраняет два named volumes для инспекции, как предусмотрено скриптом. Финальный `docker ps` содержит только ранее запущенный сторонний контейнер; запущенных тестовых контейнеров нет. Глобальный prune и удаление чужих данных не выполнялись. [Docker final](../../var/compatibility/regression-0cc17bc/docker-final-running.log) · [Regression project list](../../var/compatibility/regression-0cc17bc/docker-final-regression.log) · [Restart status](../../var/compatibility/regression-0cc17bc/docker-final-restart.log) · [Disk usage](../../var/compatibility/regression-0cc17bc/docker-final-df.log).

HEAD сохранён `0cc17bc8e94746a9e68916393b8de98fe62970b8`. Все модификации ограничены итоговым отчётом, `TEST-SPEC-STATUS.md` и временными диагностическими артефактами в игнорируемом `var/compatibility/regression-0cc17bc/`. Исходники и тесты не изменены, коммит отсутствует. Сырые JSON/trace или логи каждого набора расположены в [каталоге регрессии](../../var/compatibility/regression-0cc17bc/), в том числе в `source-lf/var/compatibility/` для штатного runner.
