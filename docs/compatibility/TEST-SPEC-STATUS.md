# Статус совместимости

[Спека](KIBANA-8.19.25-TEST-SPEC.md) · [Запуск](TESTING.md) · [История прогонов](archive/TEST-SPEC-STATUS.md) · [Реестр дефектов](archive/compatibility-issues.md)

## Контрольная точка 9 декабря 2026 года

Опубликованный сквош `98df536a3db5fdc945b9ee23ded15730fb6be943` содержит те же исходники, тесты и конфигурацию сборки, что и проверенный снимок `24443cf`. Сверка Git выявила изменения только в `TEST-SPEC-STATUS.md` и `TESTING.md`. В отчётах сохранён SHA фактической сборки.

Проверен чистый HEAD ветки `main` **`24443cfefe26a939d8746b2c0adf18eeb1550d4c`**, дерево `1eb26b4bb07974794d799c48e063dc1743341b49`. Перед архивацией `git status --porcelain=v1 --untracked-files=all` был пуст. Снимок содержит подсчёт total по бакетам, отказ от неограниченной сортировки и проверку этого отказа при `match_none`. Адаптер, раннер и Go-проверки использовали один архив. SHA-256 архива `f106f254a7933b369e509b60370c470a0fd240f7d2ef2c153553502bb184773a`. Все 238 путей совпали с Git после нормализации CRLF. [Снимок](../../var/compatibility/control-24443cf/snapshot.json) · [Сверка файлов](../../var/compatibility/control-24443cf/snapshot-verification.json)

| Компонент | Версия | Digest |
|---|---|---|
| Kibana | 8.19.25 на обоих стендах | `sha256:c6750ac07387a705f0bcb5b351ef2192cf8a66c16ad0080f701dc4181a91480c` |
| Elasticsearch | 8.19.25 | `sha256:5bfdf4313b9bc05c0d46fe219d6e67710eb0c7654ed6c275167bdf9beefc56f0` |
| VictoriaLogs | 1.54.0 | `sha256:ee4e820cac3721f5f5d91641b950c22439593adc4224f9655e5333d5a84c1dfe` |
| Базовый образ раннера | Playwright 1.55.1 noble | `sha256:2f29369043d81d6d69a815ceb80760f55e85f5020371ad06a4d996f18503ad1c` |
| Go для тестов | 1.26.11 | `sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62` |
| Go для сборки адаптера | 1.26.11 Alpine | `sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab` |

Docker Engine 27.5.1, Compose v2.32.4-desktop.1, Linux amd64. За раз работали один изолированный проект и один процесс раннера. Compose запускался с `--parallel 1`. Дайджесты базовых образов сборки зафиксированы BuildKit. Вспомогательный `docker image inspect` подтвердил три закреплённых образа стендов и Go для тестов. Образ Playwright доступен сборщику, а отдельной записи о нём в локальном списке образов daemon не было. [Журнал сборки](../../var/compatibility/control-24443cf/pr-build.log) · [Проверка образов](../../var/compatibility/control-24443cf/resolved-pins.log)

### Покрытие и результаты

| Группа | Уникальные кейсы | Итог |
|---|---:|---|
| REST на обоих стендах | 18 | Все прошли, включая изолированный `P0-ES-MULTI` и `TENANT-MSEARCH` с override. [P0-ES-MULTI](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-00-53.437Z/coverage-report.json) · [TENANT-MSEARCH](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-08-59.554Z/coverage-report.json) |
| REST только на эталоне | 1 | `ES-KQL-REST` прошёл 21 исходный тест Elasticsearch и 78 запросов для серверного `query.kql`. Кандидат помечен `not-applicable`. [Отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-49-50.408Z/coverage-report.json) |
| Playwright | 33 | Все прошли после повторов. Включает 24 проверки Discover, 7 Dashboard и 2 фазы сохранности. [Матрица по ID](../../var/compatibility/control-24443cf/case-matrix.md) |

Каталог закреплённого раннера содержит 56 регистраций. В текущем профиле прошли **52 из 52 уникальных ID** после повторов. Машинная сверка не обнаружила пропущенных или лишних ID. В первом `starter` прошли 40 из 43, включая оба направления Load more. Четыре ES|QL-кейса, архивный FTR и `full` исключены. [Каталог](../../var/compatibility/control-24443cf/catalog.log) · [Матрица JSON](../../var/compatibility/control-24443cf/case-matrix.json) · [Первый starter](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-49-50.408Z/coverage-report.json)

`go test -race -count=1 ./...`, `go vet ./...`, целевые проверки `match_none` и фонового обновления кеша прошли. Локальный `pr` прошёл 3 из 3 на обоих стендах. Его ID входят в общий итог. [Go race](../../var/compatibility/control-24443cf/go-race.log) · [Go vet](../../var/compatibility/control-24443cf/go-vet.log) · [Match none](../../var/compatibility/control-24443cf/go-match-none.log) · [Кеш](../../var/compatibility/control-24443cf/go-field-cache.log) · [Отчёт pr](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-48-26.069Z/coverage-report.json)

В сравнительных `ES-PAGINATION-EXTENDED`, `ES-SORT-DATE-NANOS`, `P0-ES-PAGE` и `DISC-SORT-MIXED-DATES` эталон выполнил исходные проверки выдачи, курсоров или форматов. У кандидата проверен предусмотренный контрактом HTTP 400 `unsupported_feature` для ненулевого `from`, `collapse` или сортировки вне поддерживаемой формы. Проверки некорректного смещения сохранили свои ошибки валидации. [REST и UI-отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-49-50.408Z/coverage-report.json)

### Первые сбои и повторы

| Кейс | Первый результат кандидата при TTL 5m | Отдельный повтор |
|---|---|---|
| `P1-DASH-SEARCH-BY-VALUE` | Меню панели после клонирования оставалось видимым дольше 5 секунд. [Отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-49-50.408Z/coverage-report.json) | [Прошёл](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-13-27.115Z/coverage-report.json) при TTL 5m. |
| `DISC-KQL-BASIC` | `date_field` не был доступен для поиска при подготовке. [Отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-49-50.408Z/coverage-report.json) | [Прошёл](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-14-39.076Z/coverage-report.json) при TTL 1s. |
| `DISC-KQL-EXISTS` | `date_field` не был доступен для поиска при подготовке. [Отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-49-50.408Z/coverage-report.json) | [Прошёл](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-15-46.874Z/coverage-report.json) при TTL 1s. |
| `DISC-FILTER-EDITOR-MESSAGES` | Кеш не показал `event_id` как доступное для поиска поле `text`. [Отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-03-20.376Z/coverage-report.json) | [Прошёл](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-16-48.221Z/coverage-report.json) при TTL 1s. |
| `DISC-STREAM-FIELDS` | Кеш не показал `event_id` как доступное для поиска поле `text`. [Отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-07-10.486Z/coverage-report.json) | [Прошёл](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-18-29.499Z/coverage-report.json) при TTL 1s со stream override. |

Эталон прошёл все пять первых попыток. Для `DISC-SIDEBAR-INFERRED-MULTI-FIELD` TTL 1s использовался с первого запуска по профилю проверки автообнаружения полей. Сверка `compose config` подтвердила, что повторные флаги одного TTL override в журнале не влияли на итоговую конфигурацию. При воспроизведении сценарий передаёт этот файл один раз. [Сверка override](../../var/compatibility/control-24443cf/override-verification.json) UI-проверки редактора фильтров, объявленных и выведенных `.keyword`, знаков **+ / −** и Top values отражены в отдельных отчётах. [Объявленные поля](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-05-10.212Z/coverage-report.json) · [Выведенные поля](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-06-11.200Z/coverage-report.json) · [Override TTL](../../var/compatibility/control-24443cf/field-cache.compose.yml)

### Сохранность Dashboard и изоляция тенантов

`DASH-SAVED-SEARCH-STARTER` отдельно прошёл на обоих стендах. В проверке сохранности контейнеры Elasticsearch и адаптера заменены, имена томов остались `reference-search-data` и `candidate-saved-objects` в том же проекте. В обеих фазах сохранились ссылки Dashboard → saved search → data view, порядок `event-3`, `event-2` и total 2 в Discover. Прикладное содержимое объектов совпало. Служебное поле `version` на кандидате изменилось. В `TENANT-MSEARCH` запросы A → B → A вернули `tenant-a-event`, `tenant-b-event`, `tenant-a-event` с total 1 в каждом элементе. [Сохранённый поиск](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-02-34.199Z/coverage-report.json) · [До замены](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-09-27.008Z/coverage-report.json) · [После замены](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-10-18.624Z/coverage-report.json) · [Тома до](../../var/compatibility/control-24443cf/restart-backends-before.log) · [Тома после](../../var/compatibility/control-24443cf/restart-backends-after.log)

### Перехват VictoriaLogs

Одно обновление `CLASSIC-HISTOGRAM` с KQL `level: info and @timestamp >= "2026-01-09T00:00:10.000Z"` отправило два `POST /logs/_async_search`. Страница использовала `size: 500` и `track_total_hits: false`, график — `size: 0` и `track_total_hits: true`. В VictoriaLogs ушли ровно два запроса в окне `start=2026-01-09T00:00:00Z`, `end=2026-01-09T00:03:00.000000001Z`. Фактический LogsQL страницы и графика в этом порядке.

```text
level:info AND _time:>=2026-01-09T00:00:10Z
level:info AND _time:>=2026-01-09T00:00:10Z | stats by (_time:1m) count() as count
```

Запрос страницы с `limit=501` вернул 14 строк NDJSON, 4 084 байта. Запрос гистограммы вернул 3 строки, 136 байт. Отдельных вызовов `stats count()` при этом обновлении было **0**. Ответ графика содержал `hits.total = {value: 14, relation: "eq"}`, ключи `00:00Z`, `00:01Z`, `00:02Z` и `doc_count` **[1, 12, 1]**. Страница на проводе содержала `late`, `minute-21` … `minute-10`, `early`. Видимые ID, total и бакеты совпали с эталоном. После клика по среднему бакету совпали total 12 и порядок обеих страниц. [Отчёт](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-10-58.146Z/coverage-report.json) · [Запросы и ответы Kibana](../../var/compatibility/control-24443cf/histogram-es-wire.log) · [Вызовы VictoriaLogs](../../var/compatibility/control-24443cf/histogram-vl-wire.log)

Клик по `event_id` дал HTTP 400 `unsupported_feature` с сообщением `Sorting by "event_id" is unsupported for log searches. Use the @timestamp sort in Discover.` В интервале отказа было **0** вызовов `/select/logsql/query`. Возврат к `@timestamp` восстановил total 14 и `grid-14` … `grid-09`. Оба Load more передали кортеж `search_after` и догрузили ожидаемые ID. В обоих направлениях первая страница получила 13 строк одним вызовом, догрузка — 3 строки двумя вызовами, включая чтение группы timestamp курсора. Для `asc` запрос страницы использовал `* | sort by (_time asc)`; для `desc` использовался `*` с `limit=13`. Эти числа описывают трафик ответов. Внутренние `RowsProcessed` и клиентская задержка для этих действий отдельно не измерялись. [Отказ и восстановление](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-12-19.111Z/coverage-report.json) · [Оба направления](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T07-49-50.408Z/coverage-report.json) · [Сводка перехвата](../../var/compatibility/control-24443cf/traffic-confirmation.json)

Живая проверка `match_none` подтвердила ноль вызовов `/select/logsql/query` с неподдерживаемой сортировкой как с `global`, так и без неё. Оба запроса вернули 400. Допустимая сортировка вернула пустые hits с точным total 0. При `size: 0` запрос `* | stats count() as count` вернул глобальный `doc_count=16`. [Перехват](../../var/compatibility/control-24443cf/histogram-match-none.log)

Отдельный прогон Top values подтвердил один вызов на выборку и точные счётчики. Фактический LogsQL использовал исходное поле `sample_component`.

```text
fixture:compat-discover-top-values | sort by (_time desc, _stream_id, _msg, _id) limit 5000 | stats by (sample_component) count() as count, count(sample_component) as __sample_value_count
```

Перехват зафиксировал 14 строк статистики и 961 байт ответа. После одного прогрева выполнено пять измерений. Медианы замера кандидата составили `RowsProcessed=16 384` и `BytesReadTotal=18 243` по отдельным повторам `query_stats`. Медиана времени запроса адаптера составила 15,55 мс, времени выполнения по `query_stats` — 13,28 мс. [Отчёт Top values](../../var/compatibility/control-24443cf/source/var/compatibility/2026-12-09T08-13-09.794Z/discover-top-values-rest.json)

### Команды и очистка

Команды воспроизведения из корня репозитория в `cmd.exe`. Управляющий сценарий запускает Docker и Compose из `source` и последовательно удаляет каждый проект через `down -v`. Журнал содержит фактические аргументы, коды завершения и пути к отчётам.

```bat
git status --porcelain=v1 --untracked-files=all
git rev-parse HEAD "HEAD^{tree}"
mkdir var\compatibility\control-24443cf\source
git -c core.autocrlf=true archive --format=tar --output=var/compatibility/control-24443cf/source.tar 24443cfefe26a939d8746b2c0adf18eeb1550d4c
tar -xf var/compatibility/control-24443cf/source.tar -C var/compatibility/control-24443cf/source
node var/compatibility/control-24443cf/run-control.cjs go pr shared
node var/compatibility/control-24443cf/run-control.cjs catalog isolated focused top retry cleanup
node var/compatibility/control-24443cf/collect.cjs
node var/compatibility/control-24443cf/confirm-traffic.cjs
```

Удалены 19 изолированных проектов. Проверка по префиксу `kvl-ctl-24443cf` вернула пустые списки контейнеров, сетей и томов. [Журнал команд](../../var/compatibility/control-24443cf/commands.jsonl) · [Сценарий запуска](../../var/compatibility/control-24443cf/run-control.cjs) · [Override перехвата](../../var/compatibility/control-24443cf/capture.compose.yml) · [Трассировщик](../../var/compatibility/control-24443cf/trace.mjs)

## Отказ от неограниченного чтения для страницы Discover

Проверки выполнены на Kibana и Elasticsearch **8.19.25**, VictoriaLogs **1.54.0** и Go **1.26.11**. Кандидат собран из рабочего дерева на `894c916` с оптимизацией точного total гистограммы.

| Проверка | Результат |
|---|---|
| HTTP-регрессия | На исходном коде `TestLogPageRejectsUnboundedReads` получил 200 и чтение строк вместо отказа, а смешанный `_msearch` выполнил оба элемента. После изменения `_search` и `_async_search` возвращают HTTP 400 `unsupported_feature` для другой колонки, ненулевого `from`, `collapse` и неподдерживаемой формы сортировки по времени. Перехват разделяет `/field_names` и `/select/logsql/query`. Во всех отклонённых запросах вызовов `/select/logsql/query` нет. Смешанный `_msearch` возвращает одну ограниченную страницу и отказ в соседнем элементе. |
| Go с `-race` | Весь набор прошёл. В частности, сохранены ошибки некорректного DSL и `search_after`, а гистограмма при `size: 0` выполняется даже при наличии опций неподдерживаемой страницы. |
| `DISC-GRID-UNSUPPORTED-SORT` | Оба стенда прошли. Клик по `event_id` отправил `@timestamp desc`, `event_id asc`, `_doc desc`. Эталон обработал сортировку. Кандидат показал `Sorting by "event_id" is unsupported for log searches. Use the @timestamp sort in Discover.` и не вызвал `/select/logsql/query` в интервале отказа. После возврата к `@timestamp` видны total 14 и `grid-14` … `grid-09` в исходном порядке. [Отчёт](../../var/compatibility/2026-12-08T21-43-38.435Z/coverage-report.json) · [Фрагмент перехвата](../../var/compatibility/2026-12-08T21-43-38.435Z/unsupported-sort-traffic.json) |
| Load more | Оба направления прошли на обоих стендах. [Новые сначала](../../var/compatibility/2026-12-08T21-44-11.821Z/coverage-report.json) · [Старые сначала](../../var/compatibility/2026-12-08T21-44-25.714Z/coverage-report.json) |
| `CLASSIC-HISTOGRAM` | Оба стенда прошли сверку ID, total, бакетов и перехода по клику на бакет. [Отчёт](../../var/compatibility/2026-12-08T21-44-43.459Z/coverage-report.json) |
| `pr` | Три из трёх на обоих стендах. Проверены KQL, размеры страницы и накопительная агрегация. [Отчёт](../../var/compatibility/2026-12-08T21-45-11.756Z/coverage-report.json) |
| `DISC-SORT-MIXED-DATES` | Эталон сохранил проверки порядка и девяти знаков дробной части для пользовательского `timestamp`. Кандидат показал отказ с именем поля. [Отчёт](../../var/compatibility/2026-12-08T21-45-50.645Z/coverage-report.json) |
| `rest` | 17 из 17 зарегистрированных кейсов прошли, из них один выполняется только на эталоне. `ES-PAGINATION-EXTENDED`, `ES-SORT-DATE-NANOS` и `P0-ES-PAGE` сохраняют исходные утверждения Elasticsearch. Кандидат явно отклоняет ненулевой offset, collapse и сортировку вне поддерживаемой формы. [Отчёт](../../var/compatibility/2026-12-08T21-46-02.104Z/coverage-report.json) |
| Stream fields и виртуальный `.keyword` | На отдельном проекте с `PROXY_STREAM_FIELDS` прошли оба REST-скрипта. Ненулевой `from` и `collapse` проверены со stream selector и нулём чтений логов. Первый запуск `.keyword` в основном проекте остановился на маппинге прогретого кеша. [Stream fields](../../var/compatibility/2026-12-08T21-48-14.682Z/stream-fields-rest.json) · [`.keyword`](../../var/compatibility/2026-12-08T21-47-56.489Z/keyword-rewrite-rest.json) · [Первый запуск](../../var/compatibility/2026-12-08T21-47-13.138Z/keyword-rewrite-rest.json) |
| Историческое сравнение страниц | `discover-page-perf.mjs` прошёл с эталонным адаптером `d1eb12a`. У кандидата `from` и `collapse` вернули 400 при нуле вызовов VictoriaLogs. Отчёт отдельно хранит число вызовов, переданные строки, байты и задержку. `RowsProcessed` в этом прогоне не снимался. [Отчёт](../../var/compatibility/2026-12-08T21-48-25.493Z/discover-page-performance.json) |

Команды прогона из корня репозитория в `cmd.exe`.

```bat
docker run --rm --mount type=bind,source=%CD%,target=/src,readonly -w /src golang:1.26.11 go test -race ./internal/proxy -run Unbounded -count=1
docker run --rm --mount type=bind,source=%CD%,target=/src,readonly -w /src golang:1.26.11 go test -race ./...

set "PAGE_COMPOSE=docker compose -p kvl-discover-page-policy-20261209 -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml -f var/discover-count-investigation/compose.yml"
%PAGE_COMPOSE% build checks
%PAGE_COMPOSE% up -d --build kibana-reference kibana-candidate
%PAGE_COMPOSE% run -T --no-deps --rm checks case DISC-GRID-UNSUPPORTED-SORT
%PAGE_COMPOSE% run -T --no-deps --rm checks case DISC-GRID-LOAD-MORE
%PAGE_COMPOSE% run -T --no-deps --rm checks case DISC-GRID-LOAD-MORE-OLD-NEW
%PAGE_COMPOSE% run -T --no-deps --rm checks case CLASSIC-HISTOGRAM
%PAGE_COMPOSE% run -T --no-deps --rm checks pr
%PAGE_COMPOSE% run -T --no-deps --rm checks case DISC-SORT-MIXED-DATES
%PAGE_COMPOSE% run -T --no-deps --rm checks rest
%PAGE_COMPOSE% run -T --no-deps --rm --entrypoint node checks /tests/keyword-rewrite-rest.mjs --rest-only
mkdir var\discover-page-policy-baseline
git archive --format=tar --output=var/discover-page-policy-baseline/d1eb12a.tar d1eb12a
tar -xf var/discover-page-policy-baseline/d1eb12a.tar -C var/discover-page-policy-baseline
docker build -t kvl-adapter-baseline:d1eb12a var/discover-page-policy-baseline
%PAGE_COMPOSE% up -d adapter-baseline
%PAGE_COMPOSE% run -T --no-deps --rm --entrypoint node checks /tests/discover-page-perf.mjs
%PAGE_COMPOSE% down -v

set "STREAM_COMPOSE=docker compose -p kvl-discover-page-policy-stream-20261209 -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml -f docker/docker-compose.compatibility-stream-fields.yml"
%STREAM_COMPOSE% build checks
%STREAM_COMPOSE% up -d --build elasticsearch adapter
%STREAM_COMPOSE% run -T --no-deps --rm --entrypoint node checks /tests/keyword-rewrite-rest.mjs --rest-only
%STREAM_COMPOSE% restart adapter
%STREAM_COMPOSE% run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --rest
%STREAM_COMPOSE% down -v
```

### Проверка сортировки при `match_none`

До исправления `go test -race ./internal/proxy -run TestLogPageMatchNone -count=1` воспроизвёл HTTP 200 в обоих запросах с сортировкой по `container.name`. Вариант с `global` отправил `* | stats count() as count`. После переноса проверки оба запроса возвращают HTTP 400 `unsupported_feature` с именем колонки и нулём вызовов `/select/logsql/query`. Допустимая сортировка с `match_none` возвращает пустые `hits` и точный total 0. При `size: 0` агрегация `global` выполняется одним вызовом. Целевой прогон `go test -race ./internal/proxy -run LogPage -count=1 -v`, включая проверки ошибок DSL и курсора, и полный `go test -race ./...` прошли.

## Точный total гистограммы Classic Discover

На Kibana и Elasticsearch **8.19.25** и VictoriaLogs **1.54.0** кейс `CLASSIC-HISTOGRAM` прошёл на эталоне и кандидате. В обоих KQL-сценариях совпали total `14`, порядок первой страницы (`late`, затем `minute-21` … `minute-13`) и бакеты `00:00Z → 1`, `00:01Z → 12`, `00:02Z → 1`. После клика по среднему бакету совпали total `12`, бакет `00:01Z → 12` и порядок событий на двух страницах (`minute-21` … `minute-12`, затем `minute-11` и `minute-10`). [Отчёт после изменения](../../var/compatibility/2026-12-08T21-25-20.092Z/coverage-report.json) · [Контрольный отчёт до изменения](../../var/compatibility/2026-12-08T21-17-56.334Z/coverage-report.json)

На одном обновлении с KQL `level: info and @timestamp >= "2026-01-09T00:00:10.000Z"` Kibana отправила два `POST /logs/_async_search`. Страница использовала `size: 500` и `track_total_hits: false`, а график — `size: 0`, `track_total_hits: true` и минутную гистограмму. Для обоих запросов окно VictoriaLogs было `start=2026-01-09T00:00:00Z`, `end=2026-01-09T00:03:00.000000001Z`. [Перехват Kibana до изменения, строки 53–54](../../var/discover-count-investigation/kibana-to-adapter.ndjson#L53-L54) · [Перехват после изменения, строки 53–54](../../var/discover-count-investigation/kibana-to-adapter-after.ndjson#L53-L54)

Число вызовов `/select/logsql/query` снизилось с **3 до 2**. `RowsProcessed` и время ответа отдельно не измерялись. [VictoriaLogs до изменения, строки 303–305](../../var/discover-count-investigation/adapter-to-vl.ndjson#L303-L305) · [VictoriaLogs после изменения, строки 301–302](../../var/discover-count-investigation/adapter-to-vl-after.ndjson#L301-L302) · [Контрольный повтор](../../var/discover-count-investigation/replay.ndjson)

| Запрос | Фактический LogsQL до изменения | Фактический LogsQL после изменения |
|---|---|---|
| Страница (`limit=501`) | `level:info AND _time:>=2026-01-09T00:00:10Z` | `level:info AND _time:>=2026-01-09T00:00:10Z` |
| Отдельный total | `level:info AND _time:>=2026-01-09T00:00:10Z \| stats count() as count` | — |
| Гистограмма | `level:info AND _time:>=2026-01-09T00:00:10Z \| stats by (_time:1m) count() as count` | `level:info AND _time:>=2026-01-09T00:00:10Z \| stats by (_time:1m) count() as count` |

`TestDiscoverHistogramTotal` перехватывает HTTP-вызовы VictoriaLogs. До изменения сценарии с 14 и 0 совпадений падали на двух вызовах вместо одного. После изменения весь набор с `-race` прошёл. Тест проверил `hits.total` с `relation: "eq"`, ключи и `doc_count` бакетов, окно, заголовки tenant и вариант со stream selector. При `min_doc_count: 2` остался один видимый бакет на 12 событий, а отдельный `count()` вернул точный total `14`. `track_total_hits: false` пропустил подсчёт, а числовое значение сохранило отдельный подсчёт.

Команды из корня репозитория в `cmd.exe`. Изолированный проект остановлен последней командой.

```bat
docker run --rm --mount type=bind,source=%CD%,target=/src,readonly -w /src golang:1.26.11 go test -race ./internal/proxy -run ^TestDiscoverHistogramTotal$ -count=1
docker run --rm --mount type=bind,source=%CD%,target=/src,readonly -w /src golang:1.26.11 go test -race ./...

set "DISCOVER_COMPOSE=docker compose -p kvl-discover-count-20261209 -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml -f var/discover-count-investigation/compose.yml"
%DISCOVER_COMPOSE% build checks
%DISCOVER_COMPOSE% up -d --build kibana-reference kibana-candidate
%DISCOVER_COMPOSE% run -T --no-deps --rm checks case CLASSIC-HISTOGRAM
%DISCOVER_COMPOSE% logs --no-log-prefix adapter-trace > var\discover-count-investigation\kibana-to-adapter-after.ndjson
%DISCOVER_COMPOSE% run -T --no-deps --rm -v "%CD%/var/discover-count-investigation/read-traffic.mjs:/read-traffic.mjs:ro" --entrypoint node checks /read-traffic.mjs > var\discover-count-investigation\adapter-to-vl-after.ndjson
%DISCOVER_COMPOSE% down -v
```

## Контрольная точка 8 декабря 2026 года

Контрольный прогон выполнен из чистого Git-архива `1c6c91024d47b64f655f07848d467001fe11fc0e`. Опубликованный сквош **`a7a1bb89cdd29fe5bf23c7eee25f49ec4bee9f57`** содержит те же исходники, тесты и конфигурацию сборки. `git diff --name-status 1c6c910 a7a1bb8` показал только изменения Markdown-документов. В артефактах сохранён SHA фактической сборки.

Стенды использовали Kibana и Elasticsearch **8.19.25**, VictoriaLogs **1.54.0**, Go **1.26.11** и Playwright **1.55.1 noble**. Тестовые Compose-проекты удалены. [Версии, digest и команды](archive/TEST-SPEC-STATUS.md#контрольный-прогон-8-декабря-2026-года) · [Журнал вызовов](../../var/compatibility/control-1c6c910/commands.jsonl)

| Набор | Итог |
|---|---|
| Go | `go test -race ./...` и `go vet ./...` прошли. HTTP-тест подтвердил, что прогретый поиск завершился при заблокированном `/field_names`. |
| Локальный `pr` | 3 из 3 на обоих стендах. Разовая проверка чувствительности по ID и `doc_count` пройдена ранее. [Проверка чувствительности](archive/TEST-SPEC-STATUS.md#приёмка-текущего-профиля) |
| REST | 19 из 19 зарегистрированных кейсов текущего профиля. `ES-KQL-REST` исполняется на эталоне, `P0-ES-MULTI` и `TENANT-MSEARCH` запускались отдельно. Дополнительные REST-проверки stream fields и `.keyword` также прошли. |
| Playwright | 32 из 32 с учётом повторов. 27 подтверждены с TTL `5m`, пять — с тестовым `1s`. |

Четыре UI-кейса с TTL `5m` остановились на видимости добавленных после прогрева полей. `DISC-KQL-BASIC`, `DISC-KQL-EXISTS`, `DISC-FILTER-EDITOR-MESSAGES` и `DISC-STREAM-FIELDS` прошли в свежих стендах с `1s`. `DISC-SIDEBAR-INFERRED-MULTI-FIELD` сразу запускался с `1s`. Таймаут `P1-DASH-SEARCH-BY-VALUE` на эталоне не повторился в свежем стенде со штатным TTL. [Матрица 51 кейса](../../var/compatibility/control-1c6c910/case-matrix.md) · [Первичные сбои и повторы](archive/TEST-SPEC-STATUS.md#сбои-и-отдельные-повторы)

## Что подтверждено

| Область | Проверки |
|---|---|
| Classic KQL и UI-фильтры | 72 выражения из закреплённых наборов плюс отдельные кейсы композиции, масок, метаданных и nested. Проверены все шесть операторов редактора, длинные сообщения, кнопки **+ / −**, объявленные и виртуальные `.keyword`. |
| Время, сортировка и пагинация | Абсолютные и относительные интервалы, клик по гистограмме, точные date-курсоры и порядок при одинаковых timestamp, локальные страницы и серверный **Load more** в обоих направлениях. |
| A1–A3 | Гистограммы и DST, terms и порядок бакетов, дочерние метрики, pipeline и composite. Отдельно проверены легенда и фильтр Discover. |
| Dashboard и рестарт | Сохранённые поиски, фильтры, пустое окно, повторное открытие, сценарии Lens, локальный диапазон панели. Обе фазы замены backend с прежними томами подтвердили сохранность ссылок и порядок событий. |
| Stream fields и тенанты | `app` и виртуальное `app.keyword` используют один селектор при подходящем фильтре. Проверены область агрегации, физические подполя, `_msearch` A → B → A и контракт для исторических логов без метки. [Результаты stream fields](archive/TEST-SPEC-STATUS.md#поля-стримов-в-discover-и-kql) |

## Замеры

| Сценарий | Старый адаптер → кандидат |
|---|---|
| Discover, первая страница `desc`, 24 001 совпадение | 24 001 → 26 строк по сети, 11 964 482 → 12 998 байт. Медиана 276,46 → 6,70 мс за три повтора. Внутренние `RowsProcessed` и `BytesReadTotal` первой страницы совпали. [Все окна и направления](archive/TEST-SPEC-STATUS.md#пагинация-discover) |
| Top values | 2 → 1 запрос, 32 768 → 16 384 обработанные строки, 36 486 → 18 243 байта внутреннего чтения. Медиана 31,70 → 16,87 мс за пять повторов. Переданный ответ вырос с 596 до 961 байта. Состав выборки и бакеты совпали. [Детали](archive/TEST-SPEC-STATUS.md#top-values) |
| Точный фильтр по stream field | На фикстуре одного окна обычный фильтр и селектор вернули те же 64 ID и `doc_count=64`. Селектор сократил `BlocksProcessed` с 96 до 1 и `RowsProcessed` с 6 144 до 64. [Детали](archive/TEST-SPEC-STATUS.md#сравнительный-замер-victorialogs) |

## Ограничения и отложенные проверки

- Discover поддерживает ограниченную выгрузку для `@timestamp` + `_doc` в обоих направлениях. Ненулевой `from`, `collapse` и сортировка вне этого пути отклоняются при запросе строк. Прогретый поиск использует фоновый кеш. Каждый запрос обнаружения полей охватывает весь период хранения.
- Архивный FTR и ES|QL остаются за рамками текущего контрольного профиля. Четыре кейса ES|QL прошли на обоих стендах 1 декабря в отдельном профиле. Дочерние агрегации поддерживаются для части форм гистограммы. [Отчёт ES|QL](archive/TEST-SPEC-STATUS.md#повтор-esql-1-декабря-2026-года) · [Ограничения API](../API.md#aggregation-coverage)
- Полная классификация `inventory`, сверка регистраций с раннерами Kibana и режим `full` отложены. Условные UI-сценарии, Lucene и миграции между версиями перечислены в спеке. [История инвентаризации](archive/TEST-SPEC-STATUS.md#открытые-проверки)

Ссылки на `var/compatibility/` ведут к локальным артефактам прогона. Команды, таблицы и выводы сохранены в архивной документации.
