# Статус выполнения спеки Kibana 8.19.25

> Архив до сокращения документации. Текущие требования, команды и результаты приведены в [актуальной спеке](../KIBANA-8.19.25-TEST-SPEC.md), [руководстве](../TESTING.md) и [статусе](../TEST-SPEC-STATUS.md).

[Спецификация тестирования](KIBANA-8.19.25-TEST-SPEC.md)

Статус обновляется после каждого сравнительного прогона. Текущий этап охватывает тесты, фикстуры, изолированные стенды и отчёты. Подтверждённые расхождения ведутся как отдельные задачи. [Задачи по совместимости](compatibility-issues.md)

## Контрольный прогон 8 декабря 2026 года

Проверенная ревизия `1c6c91024d47b64f655f07848d467001fe11fc0e`,
ветка `main` на пять коммитов впереди `origin/main`. Перед запуском
`git status --porcelain=v1 -uall` был пуст. В исходной папке есть игнорируемый
Go-пакет `var/release-save-control`. Контрольные Go-проверки, адаптер и тестовый
раннер запускались из одного чистого снимка `git archive`. Первый запуск
Go из исходной папки захватил этот пакет, и его результат исключён из
контрольной точки.

| Компонент | Версия | Закреплённый digest или ID |
|---|---|---|
| Kibana на обоих стендах | 8.19.25 | `sha256:c6750ac07387a705f0bcb5b351ef2192cf8a66c16ad0080f701dc4181a91480c` |
| Elasticsearch на эталоне | 8.19.25 | `sha256:5bfdf4313b9bc05c0d46fe219d6e67710eb0c7654ed6c275167bdf9beefc56f0` |
| VictoriaLogs у кандидата | 1.54.0 | `sha256:ee4e820cac3721f5f5d91641b950c22439593adc4224f9655e5333d5a84c1dfe` |
| Playwright, базовый образ раннера | 1.55.1 noble | `sha256:2f29369043d81d6d69a815ceb80760f55e85f5020371ad06a4d996f18503ad1c` |
| Go, образ для тестов | 1.26.11 | `sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62` |

Docker Engine 27.5.1, Compose v2.32.4-desktop.1, Linux amd64 на Docker
Desktop. За раз работал один тестовый Compose-проект с одним запуском
раннера. Внутри сравнительного кейса штатный Playwright обращается к обоим
стендам.

### Go и фоновый кеш

- `go test -race ./...` из архива, без кеша результатов тестов (`GODEBUG=gocachetest=0`), код 0. [Журнал](../../../var/compatibility/control-1c6c910/go-race-fresh.log)
- `go vet ./...`, код 0. [Журнал](../../../var/compatibility/control-1c6c910/go-vet-verified.log)
- `go test -race -v ./internal/proxy -run '^TestWarmSearchCompletesDuringFieldRefresh$' -count=1`, код 0. После прогрева через `_field_caps` поиск `POST /logs/_search` вернул HTTP 200 и один результат, пока второй ответ `/field_names` оставался заблокирован. [Журнал](../../../var/compatibility/control-1c6c910/go-field-cache-verified.log)

### PR

В свежем базовом проекте прошли `DISC-KQL-STARTER`, `DISC-GRID-SIZE-OPTIONS`
и `A3-AGG-CUMULATIVE-SUM` на обоих стендах.
[Отчёт](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T08-50-09.403Z/coverage-report.json)

### REST и изоляция тенантов

Все 19 зарегистрированных REST-кейсов текущего профиля прошли. В
`starter` прошли 17 REST-кейсов с сортировкой date nanos, `search_after`,
смещением и collapse, field caps, bool и диапазонами времени, а также
10 проверок агрегаций A1–A3. Среди этих 17 `ES-KQL-REST` прогнал 21
исходный Elasticsearch-кейс и 78 запросов на эталоне, как предусмотрено
для серверного `query.kql`. `P0-ES-MULTI` прошёл в отдельном свежем проекте.
[Общий отчёт](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T08-52-00.192Z/coverage-report.json) · [P0-ES-MULTI](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-03-00.250Z/coverage-report.json)

`TENANT-MSEARCH` прошёл отдельно с
`PROXY_TENANTS=compat-tenant-a=35:1,compat-tenant-b=35:2`. Прямые поиски
вернули `tenant-a-event` и `tenant-b-event`. Пакет A → B → A вернул
`tenant-a-event`, `tenant-b-event`, `tenant-a-event` с `total=1` в
каждом элементе. Дополнительная проверка с обоими профилями также прошла.
[TENANT-MSEARCH](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-07-45.581Z/coverage-report.json) · [Стримы с тенантами](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-08-11.233Z/stream-fields-tenants.json)

В дополнительном REST-наборе прошли проверки виртуального `.keyword`
и повтор после перезапуска адаптера. С `PROXY_STREAM_FIELDS` прошли
REST-сопоставление, нативный performance и контракт смешанной истории
записи. В каждом отчёте доступны фактические запросы, ID и счётчики.
[Виртуальные .keyword](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-14-48.030Z/keyword-rewrite-rest.json) · [Повтор после рестарта](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-15-07.892Z/keyword-rewrite-rest.json) · [Поля стримов](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-12-40.768Z/stream-fields-rest.json) · [Замер стримов](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-12-55.314Z/stream-fields-performance.json) · [Контракт записи](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-12-57.725Z/stream-fields-ingestion-contract.json)

### Playwright и сверка со спекой

В обычных запусках `starter` выполнил 42 кейса, из них прошли 39.
Из 25 Playwright-кейсов общего проекта прошли 22. Ещё семь UI-кейсов
запущены в отдельных проектах, включая обе фазы рестарта. Сверка
с перечнем `TESTING.md`, требованиями Classic K1–K6, T1, S1, PG1–PG2,
A1–A3 и каталогом раннера дала 51 применимый ID. Отчёт есть для каждого.
После отдельных повторов успешно проверены 51 из 51 ID. [Матрица исполненных кейсов](../../../var/compatibility/control-1c6c910/case-matrix.md)

- Classic Discover прошёл 72 выражения KQL из четырёх исходных групп и дополнительные проверки композиции, масок, наличия dotted-полей, метаданных и nested. Проверены абсолютное и относительное время, клик по гистограмме и легенда агрегации.
- Для обеих сортировок `Load more` подтвердил локальное листание без запроса и передачу последнего кортежа в `search_after`. В перехвате кандидата первая страница прочитала 13 строк, а вторая — 3. Добавились `grid-02, grid-01` при `desc` и `grid-13, grid-14` при `asc`.
  [Load more desc](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-08-56.070Z/coverage-report.json) · [Load more asc](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-09-27.239Z/coverage-report.json) · [Клик по гистограмме](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-09-39.367Z/coverage-report.json)
- На Dashboard проверены сохранённый поиск, добавление из библиотеки, фильтрация, смена времени, отвязка, Lens и панельный диапазон. Обе фазы сохранности подтвердили ссылки на сохранённые объекты и точные ID после замены backend с прежними томами.
  [Диапазон панели](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-05-13.261Z/coverage-report.json) · [До замены](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-06-22.512Z/coverage-report.json) · [После замены](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-07-11.965Z/coverage-report.json)
- Объявленные и выведенные `.keyword` подтвердили проценты, результаты после **+ / −**, длинные ASCII и Unicode значения и один отбор по исходному полю для Top values. Для выведенных полей использован тестовый TTL 1 с.
  [Объявленное поле](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-11-44.547Z/coverage-report.json) · [Выведенное поле](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-10-46.914Z/coverage-report.json)
- В `DISC-STREAM-FIELDS` на повторе прошли фильтры, KQL, Top values, гистограмма и Load more. Перехват подтвердил запрос к исходному полю с активным селектором стрима. [Повтор стримов](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-19-59.509Z/coverage-report.json)

### Сбои и отдельные повторы

При стандартном TTL 5 минут четыре проверки остановились на видимости
новых полей в `_field_caps` в пределах 70 секунд ожидания фикстуры.
Каждый кейс повторён в свежем стенде с `PROXY_FIELD_CACHE_TTL=1s` только
в тестовом Compose override. `DISC-STREAM-FIELDS` при повторе сохранил
stream и traffic overrides. Сбой Dashboard повторно проверен на
базовом профиле. Итоги начальных запусков остаются в матрице.
[Общий запуск](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T08-52-00.192Z/coverage-report.json) · [Подготовка фильтров](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-03-28.730Z/coverage-report.json) · [Подготовка стримов](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-13-01.878Z/coverage-report.json) · [Трасса Playwright](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T08-52-00.192Z/P1-DASH-SEARCH-BY-VALUE-baseline.zip)

В колонке воспроизведения указаны аргументы команды `node "$out/run-control.cjs"` из раздела ниже. Режим `retry` повторяет сбойные кейсы по одному.

| Кейс | Ожидание | Первый результат | Воспроизведение | Отдельный повтор |
|---|---|---|---|---|
| `P1-DASH-SEARCH-BY-VALUE` | После отвязки, сохранения и повторного открытия одна панель с ID dashboard-prefix, dashboard-mozilla, dashboard-chrome в этом порядке. | На эталоне одна панель открылась. Первая ячейка event_id не появилась за 30 с. Кандидат прошёл. | `shared` | [Отчёт повтора](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-15-30.595Z/coverage-report.json) |
| `DISC-KQL-BASIC` | date_field доступно для поиска при проверке _field_caps. | На кандидате searchable=false на этапе подготовки. Эталон прошёл 14 выражений. | `shared` | [Отчёт повтора](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-16-36.180Z/coverage-report.json) |
| `DISC-KQL-EXISTS` | date_field доступно для поиска при проверке _field_caps. | На кандидате searchable=false на этапе подготовки. Эталон прошёл 8 выражений. | `shared` | [Отчёт повтора](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-17-36.131Z/coverage-report.json) |
| `DISC-FILTER-EDITOR-MESSAGES` | У event_id на автосхеме тип text и searchable=true. | На кандидате searchable отсутствовало на этапе подготовки. Эталон прошёл. | `isolated` | [Отчёт повтора](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-18-27.662Z/coverage-report.json) |
| `DISC-STREAM-FIELDS` | У fixture на автосхеме тип text и searchable=true. | На кандидате searchable отсутствовало на этапе подготовки. Эталон прошёл. | `stream` | [Отчёт повтора](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-19-59.509Z/coverage-report.json) |

### Пагинация Discover

База `d1eb12abc33aa7ef7921b67bd0dbb7f08ad53845`, размер страницы 25.
Для каждого окна, направления и шага выполнен один прогрев и три замера
с чередованием порядка адаптеров. В каждой ячейке приведены медианы в
порядке **старый адаптер / кандидат / прямой запрос VictoriaLogs**.
Задержка измерена на клиенте. Переданные строки и байты взяты из перехвата
ответов VictoriaLogs без сжатия. `RowsProcessed` и `BytesReadTotal` получены
отдельным последовательным повтором перехваченных LogsQL с `query_stats`
на тех же данных и с теми же границами, лимитами и заголовками тенанта.
Чтение для `query_stats` не входит в исходное время клиента и трафик.

| Порядок | Совпадений | Страница | Запросы к VL | `RowsProcessed` | Строки NDJSON | `BytesReadTotal` | Передано, байт | Клиент, мс |
|---|---:|---|---:|---:|---:|---:|---:|---:|
| desc | 2 001 | первая | 1 / 1 / 1 | 26 024 / 26 024 / 26 024 | 2 001 / 26 / 25 | 9 223 / 9 223 / 9 223 | 990 946 / 12 923 / 12 426 | 26,01 / 5,68 / 3,72 |
| desc | 2 001 | по курсору | 1 / 2 / 1 | 26 024 / 20 024 / 10 021 | 2 001 / 27 / 25 | 9 223 / 15 951 / 8 150 | 990 946 / 13 416 / 12 423 | 30,03 / 6,68 / 4,01 |
| desc | 24 001 | первая | 1 / 1 / 1 | 26 024 / 26 024 / 26 024 | 24 001 / 26 / 25 | 78 764 / 78 764 / 78 764 | 11 964 482 / 12 998 / 12 498 | 276,46 / 6,70 / 4,25 |
| desc | 24 001 | по курсору | 1 / 2 / 1 | 26 024 / 36 024 / 26 021 | 24 001 / 27 / 25 | 78 764 / 103 508 / 78 261 | 11 964 482 / 13 497 / 12 498 | 264,96 / 7,58 / 5,92 |
| asc | 2 001 | первая | 1 / 1 / 1 | 26 024 / 26 024 / 26 024 | 2 001 / 26 / 25 | 9 223 / 9 223 / 9 223 | 990 946 / 12 730 / 12 239 | 22,81 / 5,69 / 5,19 |
| asc | 2 001 | по курсору | 1 / 2 / 1 | 26 024 / 36 009 / 26 006 | 2 001 / 27 / 25 | 9 223 / 16 675 / 8 874 | 990 946 / 13 254 / 12 273 | 22,79 / 7,45 / 4,67 |
| asc | 24 001 | первая | 1 / 1 / 1 | 26 024 / 26 024 / 26 024 | 24 001 / 26 / 25 | 78 764 / 78 764 / 27 789 | 11 964 482 / 12 730 / 12 239 | 248,77 / 7,63 / 4,81 |
| asc | 24 001 | по курсору | 1 / 2 / 1 | 26 024 / 36 009 / 26 006 | 24 001 / 27 / 25 | 78 764 / 104 755 / 27 440 | 11 964 482 / 13 254 / 12 273 | 261,06 / 8,42 / 5,14 |

Обе проверки сверили ID и порядок строк, точные кортежи сортировки и
границы курсоров. На фикстуре с одинаковыми timestamp прошли страницы
размером 4, 4, 4, 3 и 0 без пропусков или дублей. Совпали точный total,
offset, collapse и бакеты гистограммы. На кандидате вторая страница
использует дополнительный запрос для timestamp курсора. Предел передачи
составил 27 строк даже при 24 001 совпадении. Внутреннее чтение
VictoriaLogs на этой странице зависит от направления и окна.
[Замер desc](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-08-41.758Z/discover-page-performance.json) · [Замер asc](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-08-49.034Z/discover-page-performance.json) · [Повторы query_stats](../../../var/compatibility/control-1c6c910/source/var/compatibility/page-query-stats.json)

### Top values

База `8f3c7a4fad2ca093eea2e850c54d742102fd7f5d`. Фикстура из 16 384
событий с двумя равными timestamp на границе выборки и 29 записями
без поля внутри выборки. Один прогрев и пять парных замеров в
чередующемся порядке. `RowsProcessed`, `BytesReadTotal` и время
VictoriaLogs приведены по повторам с `query_stats`. Строки и байты
взяты из сохранённого перехвата на прогреве для `/select/logsql/query`.
Остальные числа в таблице — медианы пяти замеров.

| Метрика | Старый адаптер | Кандидат |
|---|---:|---:|
| Запросы к VictoriaLogs | 2 | 1 |
| `RowsProcessed` | 32 768 | 16 384 |
| `BytesReadTotal` | 36 486 | 18 243 |
| Передано строк NDJSON | 15 | 14 |
| Передано байт | 596 | 961 |
| Сумма задержек VictoriaLogs, мс | 25,09 | 13,29 |
| Задержка REST, мс | 31,70 | 16,87 |

Совпал весь REST-ответ без `took`, включая `sample.doc_count=5000`,
`value_count=4971`, десять бакетов с тем же порядком и счётчиками и
`sum_other_doc_count=291`. Один запрос к исходному полю вместо двух
сократил внутреннее чтение вдвое. Объём переданного NDJSON вырос
на 365 байт, поскольку теперь счётчик значений передаётся по бакетам.
[Сравнительный отчёт](../../../var/compatibility/control-1c6c910/source/var/compatibility/2026-12-08T09-10-28.877Z/discover-top-values-rest.json)

### Команды и границы

Воспроизведение из корня репозитория в PowerShell. `$out` указывает на
каталог артефактов. Снимок для прогона создаётся в пустом `source`.
Для повторного прогона нужен новый `commands.jsonl`. Скрипты запуска
и замеров находятся рядом с ним.

```powershell
$sha = '1c6c91024d47b64f655f07848d467001fe11fc0e'
$out = Join-Path $PWD 'var/compatibility/control-1c6c910'
$src = Join-Path $out 'source'
New-Item -ItemType Directory -Force $src | Out-Null
git archive --format=tar --output="$out/source.tar" $sha
tar -xf "$out/source.tar" -C $src
$env:COMPAT_ADAPTER_REVISION = $sha
$env:COMPAT_ADAPTER_STATUS = 'clean'
Push-Location $src
$compose = 'docker/docker-compose.compatibility.yml'
docker compose --parallel 1 -p kvl-ctl-1c6c910-pr -f $compose run -T --build --rm checks pr
docker compose --parallel 1 -p kvl-ctl-1c6c910-pr -f $compose down -v
Pop-Location
node "$out/run-control.cjs" go shared isolated tenants pages top stream keyword
node "$out/run-control.cjs" retry
```

[Журнал точных вызовов](../../../var/compatibility/control-1c6c910/commands.jsonl)
содержит рабочие каталоги, аргументы, настройки базовых образов, коды
выхода и пути к отчётам. [Скрипт прогона](../../../var/compatibility/control-1c6c910/run-control.cjs) и
[скрипт повторов LogsQL](../../../var/compatibility/control-1c6c910/page-query-stats.mjs)
сохранены рядом с журналом. Для локального `pr` отдельно доступны
[журнал запуска](../../../var/compatibility/control-1c6c910/pr.log) и
[журнал остановки](../../../var/compatibility/control-1c6c910/pr-down.log).

Архивный FTR, четыре зарегистрированных кейса ES|QL и отложенный `full`
за пределами прогона. Сверка использует текущие реализации из спеки
и каталога раннера. Классификация полного upstream-каталога и
отложенные проверки навигации, миграций и профилей сюда не включены.
Все созданные тестовые Compose-проекты остановлены через `down -v`.
[Проверка оставшихся контейнеров и сетей](../../../var/compatibility/control-1c6c910/cleanup.log)

## Фоновое обновление кеша полей — 8 декабря 2026 года

Рабочее дерево на базе `bc23189`. Go 1.26.11, Kibana и Elasticsearch 8.19.25, VictoriaLogs 1.54.0.

### Go и поиск с задержанным ответом VictoriaLogs

До изменения `TestFieldCache_Get_returnsStaleFieldsDuringRefresh` упал с
сообщением `warm Get blocked while /field_names was pending`. После изменения
тесты с `-race` прошли во всех Go-пакетах. Они проверили один запрос на холодном
старте и один запрос при параллельных обращениях к просроченному кешу, переход на
новый список, кеширование пустого ответа, паузу после ошибок, сброс во время
обновления и TTL. Запрос discovery сохранил `query=*` без границ времени.

Проверка `TestWarmSearchCompletesDuringFieldRefresh` прогрела кеш через
`_field_caps` и удерживала второй HTTP-ответ `/field_names` с помощью канала.
Пока ответ VictoriaLogs оставался заблокирован, `POST /logs/_search` выполнил
фильтр по полю автосхемы и вернул HTTP 200 с одним совпадением.

Команды из корня репозитория в PowerShell

```powershell
$mount = "type=bind,source=$($PWD.Path),target=/src,readonly"
docker run --rm --mount $mount -w /src golang:1.26.11 go test ./internal/cache -run TestFieldCache_Get_returnsStaleFieldsDuringRefresh -count=1
docker run --rm --mount $mount -w /src golang:1.26.11 go test -race ./...
```

### Сравнение Discover на автосхеме

`DISC-SIDEBAR-INFERRED-MULTI-FIELD` прошёл на эталоне и на адаптере. Сценарий
проверил список Top values, фильтры и KQL по обнаруженному полю с `.keyword`.
Только в тестовом проекте TTL был равен одной секунде для обнаружения полей из
событий, загруженных после запуска Kibana.
[Отчёт Playwright](../../../var/compatibility/2026-12-08T08-32-34.850Z/coverage-report.json)

```powershell
New-Item -ItemType Directory -Force var | Out-Null
@'
services:
  adapter:
    environment:
      PROXY_FIELD_CACHE_TTL: 1s
'@ | Set-Content -Encoding ascii var/field-cache-test.compose.yml

$stack = @('-p', 'kvl-field-cache', '-f', 'docker/docker-compose.compatibility.yml',
  '-f', 'docker/docker-compose.compatibility-traffic.yml', '-f', 'var/field-cache-test.compose.yml')
docker compose @stack build adapter checks
docker compose @stack up -d kibana-reference kibana-candidate
docker compose @stack run -T --no-deps --rm checks case DISC-SIDEBAR-INFERRED-MULTI-FIELD
docker compose @stack down -v
```

## Выполненные проверки

| Сценарий | Происхождение | Эталон | Адаптер | Подтверждённое поведение |
|---|---|---|---|---|
| `DISC-KQL-STARTER` | `ported`, синтетический корпус на обоих стендах | Прошёл | Прошёл | Без KQL видны три события. С `level: error` остаются `event-3`, `event-2` в этом порядке. |
| `DISC-KQL-COMPOSITION` | `ported`, три точных выражения из закреплённого Jest AST | 3 из 3 | 3 из 3 | После исправления совпали группировка, приоритет операторов и сокращённая форма с явным полем. Запросы без имени поля возвращают ожидаемые одно и три события. |
| `ES-KQL-REST` | `ported`, четыре YAML-набора K1, K2, K4 и K5 | Прошли 21 кейс и 78 запросов | Не применяется | Проверены исходные totals, `_id`, типы ошибок, причины и фрагменты трассировок там, где этого требует оригинал. Это проверка серверного KQL Elasticsearch. |
| `DISC-KQL-BASIC` | `ported`, все 14 различных выражений из K1 через строку Classic | 14 из 14 | 14 из 14 | После исправления оба стенда учитывают один и тот же список полей поиска. Запрос `doc-42` даёт пустую выдачу, а OR возвращает `doc-42`, `doc-1`. |
| `DISC-KQL-MATCH` | `ported`, все 23 различных выражения из K2 через строку Classic | 23 из 23 | 23 из 23 | После исправления совпали DSL, точные ID, wildcard для текста и keyword, ошибки чисел и дат. |
| `DISC-KQL-RANGE` | `ported`, все 27 различных выражений из K4 через строку Classic | 27 из 27 | 27 из 27 | После исправления совпали границы дат, строковые диапазоны и ошибки типов. |
| `DISC-KQL-EXISTS` | `ported`, все 8 различных выражений из K5 через строку Classic | 8 из 8 | 8 из 8 | На `074a1d0` совпали точные ID для существующих полей и шаблонов. Для `non_existing_field:*` оба стенда показывают пустое состояние с `total=0`. |
| `DISC-KQL-WILDCARDS` | `ported`, выражения Kibana Jest для масок полей, кавычек, экранирования и двух настроек leading wildcard | 10 из 10 | 10 из 10 | На `e40cb48` с одинаковыми маппингами совпали точные ID и DSL, включая буквальную звёздочку, обратную косую и раскрытие `ext*`. |
| `DISC-KQL-PRESENCE` | `ported`, дополнение к исходным проверкам существования и dotted-поля | 5 из 5 | 5 из 5 с метаданными при записи | `present:*` включает пустую строку, отрицание оставляет `null` и отсутствующее поле, `present:""` возвращает только `empty`. |
| `DISC-KQL-METADATA` | `ported`, дополнение из K6 для реальных field caps и диагностики | 9 из 9 и верные типы | 9 из 9 и верные типы | `active:false` строит `match` с boolean `false`. Для `score:nope` оба стенда возвращают типизированную ошибку HTTP 400. |
| `DISC-KQL-NESTED` | `ported`, курс и две границы из исходного REST KQL, браузерный DSL записывается на эталоне | Прошёл | Прошёл | Эталон проверяет условие внутри одного вложенного объекта. Адаптер возвращает явный `unsupported_feature` в соответствующем элементе `_msearch` и выполняет независимый контрольный запрос из того же пакета. |
| `DISC-TIME-INTERSECTION` | `ported`, абсолютный выбор времени в Discover на пяти синтетических событиях | Прошёл | Прошёл | Оба стенда включают обе границы окна. Совпадающий, частично пересекающийся и непересекающийся KQL дают 3, 2 и 0 событий. |
| `DISC-TIME-RELATIVE` | `ported`, выбор Last 15 minutes в Discover с событиями на расстоянии нескольких минут от границ | 2 из 2 | 2 из 2 | На `074a1d0` оба стенда отправляют UTC-окно ровно на 15 минут и возвращают два события. При пересечении с абсолютным KQL остаётся одно и то же событие. |
| `DISC-SORT-MIXED-DATES` | `ported`, четыре исходных timestamp из `_date_nanos_mixed.ts`, два индекса с разными mapping | Прошёл | Прошёл | Совпали ID `2, 4, 3, 1` и дроби `.124000000`, `.123498765`, `.123456789`, `.123000000`. |
| `ES-SORT-DATE-NANOS` | `ported`, исходные REST-проверки `asc` и `desc` плюс явный числовой tie-break | 4 из 4 | 4 из 4 | Совпадают порядок, точные 64-битные ключи и числовой тай-брейк. |
| `P1-DISC-GRID` | `ported`, ветка размера страницы и подвала с выборкой 12 из 14 событий | Прошёл | Прошёл | Новый поиск показывает по 6 строк. Сохранённый поиск открывается с 10 строками и двумя строками на последней странице. Порядок ID совпал. При локальном перелистывании нового запроса нет. |
| `DISC-GRID-SIZE-OPTIONS` | `ported`, ветка 500 строк и наследование `rowsPerPage` на Dashboard из исходного FTR | Прошёл | Прошёл | На обоих стендах опция 500 оставляет одну страницу с 12 из 14 событий в ожидаемом порядке и сохраняет подвал. На Dashboard поиск с переопределением показывает 10 строк, поиск без него — 6 из общей настройки. |
| `DISC-ESQL-PAGINATION` | `ported`, ветка `should not split ES\|QL results into pages` из исходного FTR | Прошёл | Прошёл | Classic показывает пять из шести строк. ES\|QL в Discover и на сохранённой панели Dashboard показывает те же шесть ID в нужном порядке без кнопок страниц. |
| `DISC-ESQL-HISTOGRAM-TIME-PARAMS` | `ported`, две ветки исходного `_esql_view.ts` для индекса без `@timestamp`, три синтетические записи | Прошёл | Прошёл | Оба стенда показывают три записи без гистограммы. Запрос с `?_tstart` и `?_tend` показывает гистограмму и только `esql-flight-2` внутри окна. |
| `P1-ESQL-FILTER` | `ported`, `testTopLevelFilterBoolMerged`, три шарда, 1000 записей и 100 исходных запросов. Добавлен контроль с псевдонимом | Прошёл | Прошёл | Все исходные запросы и контроль с псевдонимом возвращают `12` типа `long`. |
| `P1-DISC-ESQL` | `ported`, запрос с группировкой, пустой и восстановленный периоды, четыре оригинальные синтаксические ошибки | Прошёл | Прошёл | Оба стенда показывают `1` и XY-гистограмму, затем пустое состояние и снова `1`. Четыре неправильных запроса дают разборчивую ошибку и одну подсветку в Monaco. |
| `ES-PAGINATION-EXTENDED` | `ported`, `date`, `date_nanos`, `field collapsing and from` и ошибки окна из REST YAML. Обычные `from/size` и исчерпанный курсор добавлены для PG1 | 17 из 17 | 17 из 17 | Совпадают смещения, числовые и форматированные курсоры, группы collapse и три HTTP 400. |
| `DISC-GRID-LOAD-MORE` | `ported`, ветка подвала FTR с проверкой серверного курсора и ID | Прошёл | Прошёл | Оба стенда перелистывают 12 загруженных строк локально. После Load more Kibana отправляет `search_after` последней строки и добавляет `grid-02`, `grid-01`. |
| `DISC-GRID-LOAD-MORE-OLD-NEW` | `adapter-specific`, переключение порядка через меню колонки времени и проверка Load more | Прошёл | Прошёл | Первая порция содержит `grid-01`–`grid-12`. Стрелки работают локально. Load more переиспользует кортеж сортировки `grid-12` и добавляет `grid-13`, `grid-14`. |
| `DISC-AGG-BREAKDOWN` | `ported`, выбор `extension.raw` и фильтр из FTR на десяти синтетических событиях | Прошёл | Прошёл | `sum_other_doc_count: 1` вызывает запрос `other-filter`. Порядок легенды `jpg`, `css`, `png`, `Other` и ID после фильтра совпали. |
| `A1-AGG-*` | `ported`, исходные YAML fixed interval и DST, детерминированная ветка Java IT для extended bounds | 3 из 3 | 3 из 3 | Совпали ключи и метки по полю `date`, переход DST, создание нулевых бакетов и формат `yyyy-MM-dd`. |
| `A2-AGG-*`, `A2-A3-AGG-TERMS-SUBAGG` | `ported`, YAML terms и детерминированный корпус Java IT | 3 из 3 | 3 из 3 | Совпали целый `total=3`, порядок по ключу, `min_doc_count`, счётчик отброшенных документов и сортировка по дочернему максимуму. |
| `A3-AGG-*` | `ported`, исходные YAML для среднего с фильтром, накопленной суммы, производной и composite | 4 из 4 | 4 из 4 | Совпали средние, накопленная сумма, производная, ключи composite, числовой `after_key` и следующая страница. |
| `CLASSIC-HISTOGRAM` | `ported`, установка абсолютного окна и клик по центру графика из `P0-DISC-SEARCH` на 16 синтетических событиях с минутными бакетами | Обе ветки прошли | Обе ветки прошли | Клик выбирает `00:01:00–00:02:00 UTC` в интерфейсе и запросе. Первый timestamp — `00:01:21.000`, все 12 ID совпали в ожидаемом порядке на двух страницах. Листание локальное. |
| `DASH-SAVED-SEARCH-STARTER` | `ported`, сохранённый поиск на синтетическом корпусе | Прошёл | Прошёл | При запуске после `P0-DASH-DISC` импорт сохраняет ID второго поиска. Совпали две строки, пустая панель и повторное открытие. |
| `SAVED-OBJECTS-BEFORE-RESTART`, `SAVED-OBJECTS-AFTER-RESTART` | `adapter-specific`, сценарий сохранности из §5.4 с экспортом зависимостей по контракту Kibana | Прошли обе фазы | Прошли обе фазы | Замена контейнеров Elasticsearch и адаптера с прежними томами сохраняет дашборд, поиск, data view, их ссылки и настройки. До и после замены Dashboard и Discover показывают `event-3`, `event-2` в этом порядке. Фаза после перезапуска не импортирует объекты и не загружает фикстуру заново. |
| `P0-DASH-DISC` | `ported`, исходный фильтр `agent is Mozilla` и три действия из FTR на синтетических событиях | Прошёл | Прошёл | Оба стенда показывают и подсвечивают одну строку `Mozilla`. Снятие фильтра возвращает три исходные строки. Действие `Open in Discover` открывает исходный сохранённый поиск. |
| `P1-DASH-SEARCH-BY-VALUE` | `ported`, обе ветки `dashboard_search_by_value.spec.ts` из Scout | Прошёл | Прошёл | Копия панели становится by value, исходная панель сохраняет связь с библиотекой. Отвязка оставляет одну панель без ссылки на библиотечный поиск. После сохранения и повторного открытия отвязанная панель возвращает те же три ID в том же порядке. |
| `P1-DASH-LENS-BY-VALUE` | `ported`, ветки treemap и pie из `dashboard_lens_by_value.spec.ts` из Scout | Прошёл | Прошёл с исправленной фикстурой | Оба стенда возвращают `bytes: long`. Treemap и pie сохраняются с одной панелью, pie отображается. |
| `P1-DASH-PANEL-TIME` | `ported`, добавление и снятие локального периода Lens by value и by reference из `panel_time_range.spec.ts` | Прошёл | Прошёл после исправления адаптера | В обеих ветках бейдж сохраняется после открытия, локальное окно показывает пустое состояние, а отключение окна восстанавливает XY-график. |
| `P0-DASH-FILTER` | `ported`, исходная pie-визуализация и клик по `4886` на шести синтетических событиях | Прошёл | Прошёл | На обоих стендах `bytes` имеет тип `long`. Один фильтр оставляет только сектор `4886` с двумя событиями после клика, сохранения и повторного открытия. |
| `P0-DASH-TIME` | `ported`, два исходных сценария со сменой времени через UI, 12 синтетических событий | Обе ветки прошли | Обе ветки прошли | На обоих стендах Histogram с `memory: double` показывает ровно десять секторов. Сохранённый поиск переходит с 12 строк на пустую таблицу без ошибок. |
| `P0-ES-PAGE` | `original` в Gradle и `ported` для сравнения по HTTP | Gradle прошёл ранее, HTTP 4 из 4 | 4 из 4 | На обоих стендах совпали три записи с исходными `_id` и ключами `sort`, затем пустая страница. Во всех ответах целый `total=3`. |
| `P0-ES-MULTI` | `original` в Gradle, `ported` в отдельном проекте | Прошёл обоими способами | Прошёл | Совпали все пять элементов в исходном порядке, включая `index_not_found_exception` для `index_3`. |
| `P0-ES-FIELDS` | Два `original` в Gradle, два запроса в HTTP-переносе | Gradle прошёл ранее, HTTP 2 из 2 | 2 из 2 | Совпали типы и их списки индексов. При выборе только `text` поле `keyword` исключено. |
| `P0-ES-BOOL` | `original` Java IT и `ported` для сравнения по HTTP | Прошёл обоими способами | Прошёл | Совпали totals `[1,0,1,0]` и исходный `_id=1` в обоих положительных ответах. |
| `P0-ES-TIME` | `original` в Gradle и `ported` для сравнения по HTTP | Прошёл обоими способами | Прошёл | После исправления BOOL по-прежнему HTTP 200 и 0 результатов при явном маппинге `dt: date`. |
| `TENANT-MSEARCH` | `adapter-specific`, профиль `multi-tenant` с `PROXY_TENANTS` | Прошёл | Прошёл | Прямые запросы возвращают записи обоих тенантов. Пакет A → B → A возвращает `tenant-a-event`, `tenant-b-event`, `tenant-a-event` с `total: 1` в каждой части. |

Артефакты первого этапа хранятся локально в `var/compatibility/2026-11-22T06-25-28.155Z/`. Отдельный прогон с остановленным адаптером в `var/compatibility/2026-11-22T06-24-24.484Z/` завершился с кодом 1 и статусом `setup-error`. После восстановления стенда результаты повторились. Команды запуска и подтверждения отдельных сценариев находятся в [руководстве по тестам](TESTING.md).

Общий прогон `starter` в `var/compatibility/2026-11-22T15-05-19.811Z/` повторил результаты прежних 12 сценариев из прогона `var/compatibility/2026-11-22T14-46-02.274Z/`. Все 12 прошли на эталоне, два прошли на кандидате. Новый `P0-DASH-TIME` в общем прогоне остановился из-за ошибки ожидания запроса в тестовом коде. После исправления отдельный повтор в `var/compatibility/2026-11-22T15-12-37.885Z/` подтвердил обе проверки на эталоне и расхождения на кандидате.

Отдельный прогон `P0-ES-MULTI` находится в `var/compatibility/2026-11-22T13-27-24.366Z/`. Оригинальные результаты Gradle сохранены в `var/test-cache/elasticsearch-104cb8651ae6/` в файлах `upstream-search-after.junit.xml`, `upstream-multi-and-fields.junit.xml`, `upstream-bool-minimum-should-match.junit.xml` и `upstream-contradicting-filters.junit.xml`. Каждый JUnit содержит исполненное имя теста и счётчики пропусков и ошибок.

Отчёт `DISC-TIME-INTERSECTION` с запросами и браузерной трассировкой кандидата находится в `var/compatibility/2026-11-22T14-04-30.028Z/`.

Отчёты T1 и S1 в `var/compatibility/`. Относительный picker и KQL — `2026-11-22T21-26-59.673Z/`, смешанные даты в Discover — `2026-11-22T21-27-12.380Z/`, REST-сортировка и tie-break — `2026-11-22T21-24-49.579Z/`.

Отчёты `ES-PAGINATION-EXTENDED`, `DISC-GRID-LOAD-MORE` и `DISC-AGG-BREAKDOWN` находятся в `var/compatibility/2026-11-22T21-38-05.208Z/`, `var/compatibility/2026-11-22T21-39-25.317Z/` и `var/compatibility/2026-11-22T21-38-13.014Z/`.

Отчёты REST-агрегаций в `var/compatibility/`, каталоги с префиксом `2026-11-22T`.

| Группа | Суффиксы каталогов |
|---|---|
| A1 DST, fixed timezone, extended bounds | `21-40-19.016Z`, `21-40-33.737Z`, `21-41-31.190Z` |
| A2 terms basic, порядок ключей, сортировка по подагрегации | `21-38-38.309Z`, `21-38-38.405Z`, `21-38-50.380Z` |
| A3 среднее, накопленная сумма, производная, composite | `21-38-50.759Z`, `21-38-50.674Z`, `21-40-38.660Z`, `21-44-24.465Z` |

Финальные отчёты KQL в `var/compatibility/`, каталоги с префиксом `2026-11-22T`.

| Сценарии | Суффиксы каталогов |
|---|---|
| REST, BASIC, MATCH, RANGE, EXISTS | `21-41-17.036Z`, `21-44-09.199Z`, `21-45-11.235Z`, `21-48-23.912Z`, `21-44-44.611Z` |
| WILDCARDS, PRESENCE, METADATA, NESTED | `21-44-20.487Z`, `21-46-04.089Z`, `21-45-26.556Z`, `21-44-07.998Z` |

Сравнительный прогон `CLASSIC-HISTOGRAM` находится в `var/compatibility/2026-11-22T20-43-39.110Z/`. Ошибка KQL на кандидате повторяет расхождение из `DISC-TIME-INTERSECTION`. Поведение клика на кандидате этой композицией пока не подтверждено. Повторный `P1-DISC-GRID` после переиспользования настроек прошёл на обоих стендах в `var/compatibility/2026-11-22T20-44-00.939Z/`.

Отчёты проверки сохранённых объектов находятся в `var/compatibility/2026-11-23T07-29-48.480Z/` до замены контейнеров и `var/compatibility/2026-11-23T07-30-42.087Z/` после неё.

Отчёты явного профиля ES&#124;QL находятся в `var/compatibility/2026-11-23T07-49-51.138Z/` для Query API и в `var/compatibility/2026-11-23T07-48-31.838Z/` для Discover.

Отчёт `DISC-GRID-SIZE-OPTIONS` с точными ID и настройками обеих панелей находится в `var/compatibility/2026-11-23T08-02-35.238Z/`.

Отчёт `DISC-ESQL-PAGINATION` с результатами Classic, ES&#124;QL Discover и Dashboard находится в `var/compatibility/2026-11-23T08-05-18.606Z/`.

Отчёт `DISC-ESQL-HISTOGRAM-TIME-PARAMS` с `_field_caps`, параметрами времени и точными ID находится в `var/compatibility/2026-11-23T08-10-43.153Z/`.

Отчёт `P1-DASH-SEARCH-BY-VALUE` находится в `var/compatibility/2026-11-23T08-14-28.925Z/`, отчёт `P1-DASH-LENS-BY-VALUE` с `_field_caps` и сообщениями Lens — в `var/compatibility/2026-11-23T08-24-30.864Z/`.

Отчёт `P1-DASH-PANEL-TIME` с обеими ветками находится в `var/compatibility/2026-11-23T08-47-41.104Z/`.

## Приёмка текущего профиля

Режим `pr` доступен для локального запуска. Он запускает `DISC-KQL-STARTER`, `DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM`. После подмен все три проверки прошли на обоих стендах, в том числе в чистом Docker-проекте. Отчёт находится в `var/compatibility/2026-11-23T12-24-46.770Z/`. Локальный `go test ./... -cover` также прошёл.

Разовые проверки чувствительности выполнены в отдельных контейнерах. Рабочие файлы и образ раннера сохранили исходные ожидания. Оба намеренно изменённых прогона завершились с кодом 1.

| Подмена | Что показал diff | Отчёт |
|---|---|---|
| `event-2` → `intentional-wrong-id` | Оба стенда показали фактический и ожидаемый ID при одинаковом `total: 2`. | `var/compatibility/2026-11-23T09-22-26.886Z/` |
| `doc_count: 3` → `doc_count: 4` | На эталоне diff показал фактический `3` и ожидаемый `4` у того же бакета. | `var/compatibility/2026-11-23T09-22-32.357Z/` |

Повторный прогон `multi-tenant` подтвердил `TENANT-MSEARCH-01`. Эталон прошёл, адаптер вернул событие из тенанта по умолчанию во всех трёх элементах `_msearch`. Отчёт находится в `var/compatibility/2026-11-23T12-47-45.037Z/`.

### Повтор на `016b7f4` с доработанными тестами

- `CLASSIC-HISTOGRAM`. В Playwright восстановлено действие из FTR `should modify the time range when a bar is clicked` — установка абсолютного окна через picker. Добавлена проверка первого отображённого timestamp после клика. Прежние синтетические события, исходная KQL-композиция и проверки бакетов, границ запроса, порядка ID и пагинации сохранены. Независимая KQL-ветка отбирает те же события через `event_id` и подтверждает клик и локальное листание на обоих стендах. Основная KQL-ветка проходит на эталоне и возвращает HTTP 400 у адаптера. Исторические даты и точные строки из архивной фикстуры FTR здесь не проверяются. Отчёты для исходного теста и повторного прогона доработанного теста находятся в `var/compatibility/2026-11-23T13-35-57.666Z/` и `var/compatibility/2026-11-23T13-38-11.231Z/`.
- `P0-DASH-DISC`. Из `saved_search_embeddable.ts` восстановлено создание через список Dashboard. Сохранены добавление поиска из библиотеки, фильтр `agent is Mozilla`, снятие фильтра, сохранение, режим просмотра и открытие `Rendering Test: saved search`. Проверки строк и `<mark>` ожидают завершения нового запроса и готовности таблицы. После сохранения тест ждёт появления кнопки смены режима. Фикстура прежняя: три синтетические записи, `agent` как `keyword` на эталоне, отдельный data view, абсолютное окно и импорт поиска по API. Архивы 2015 года и их глобальный `defaultIndex` в этом прогоне не используются. Отчёты исходного теста и повтора находятся в `var/compatibility/2026-11-23T13-36-09.157Z/` и `var/compatibility/2026-11-23T13-37-45.760Z/`.
- `TENANT-MSEARCH`. Тестовые правила `35:1` и `35:2` перенесены в отдельную Compose-конфигурацию. Набор событий, запросы и сравнение точных ID и `total` сохранены. Повтор подтвердил `TENANT-MSEARCH-01`. Отчёт `var/compatibility/2026-11-23T13-29-20.288Z/`.
- `pr`. После повторов UI-кейсов на обоих стендах прошли `DISC-KQL-STARTER`, `DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM`. Отчёт `var/compatibility/2026-11-23T13-38-37.944Z/`. Итоговые прогоны выполнены последовательно, со сменой Compose-проекта только после остановки предыдущего.
- Go unit-тесты с race detector и покрытием прошли в отдельном контейнере после остановки Compose. Команда `go test -p 2 -race -cover . ./cmd/... ./internal/...` запускает все обычные Go-пакеты репозитория без обхода локального кэша Elastic.

### Повтор после исправлений адаптера на `65a0ad7`

| Кейс | Результат | Отчёт в `var/compatibility/` |
|---|---|---|
| `CLASSIC-HISTOGRAM` | Обе ветки прошли на обоих стендах | `2026-11-23T14-30-05.247Z` |
| `DISC-TIME-INTERSECTION` | Обе границы и три пересечения совпали | `2026-11-23T14-31-01.041Z` |
| `P0-DASH-DISC` | Точная строка, её подсветка, снятие фильтра и переход в Discover совпали | `2026-11-23T14-31-17.277Z` |
| `DASH-SAVED-SEARCH-STARTER` | Пустая панель прошла на чистом стенде. При запуске после `P0-DASH-DISC` обнаружено отдельное расхождение импорта | `2026-11-23T14-24-09.097Z`, `2026-11-23T14-21-07.066Z` |
| `TENANT-MSEARCH` | Точные ID и totals совпали для двух прямых запросов и пакета A → B → A в отдельном профиле | `2026-11-23T14-32-27.566Z` |
| `pr` | Все три проверки прошли на обоих стендах | `2026-11-23T14-31-43.834Z` |

Go unit-тесты с `-race -cover` прошли. Тесты подтвердили сохранение полнотекстовых фраз `simple_query_string`, границ при scroll и маршрутизации отдельных элементов `_msearch` при чередовании тенантов.

### Импорт сохранённых поисков после исправления на `1590de0`

На одном стенде последовательно прошли `case P0-DASH-DISC` и `case DASH-SAVED-SEARCH-STARTER`. В обоих случаях тест сверяет ID назначения, возвращённый API импорта. После второго импорта API на обоих стендах вернул два отдельных поиска с исходными ID, названиями и ссылками на data view. Отчёты в `var/compatibility/2026-11-23T14-58-18.674Z/` и `var/compatibility/2026-11-23T14-59-12.241Z/`. Go unit-тесты с `-race -cover` прошли, включая совпадение по общему `originId` и исключение объектов другого типа или пространства.

Локальный `pr` прошёл 3 из 3 на обоих стендах. Отчёт в `var/compatibility/2026-11-23T14-59-50.796Z/`.

### Повтор Classic Discover на `074a1d0`

Четыре кейса запущены через `case <ID>` последовательно в одном Compose-проекте. Стартовое рабочее дерево было чистым. Тесты и фикстуры использованы из этой ревизии.

| Кейс | Эталон | Адаптер | Отчёт в `var/compatibility/` |
|---|---|---|---|
| `DISC-KQL-COMPOSITION` | 3 из 3 | 1 из 3. Воспроизведён `DISC-KQL-COMPOSITION-01` | `2026-11-23T15-07-13.861Z` |
| `DISC-KQL-BASIC` | 14 из 14 | 5 из 14. Повторились ошибки запроса без поля и расхождение `DISC-KQL-BASIC-01` | `2026-11-23T15-07-51.382Z` |
| `DISC-KQL-EXISTS` | 8 из 8 | 8 из 8. Подтверждено пустое состояние для отсутствующего поля | `2026-11-23T15-09-09.774Z` |
| `DISC-TIME-RELATIVE` | 2 из 2 | 2 из 2. Совпали ID для Last 15 minutes и пересечения с абсолютным KQL | `2026-11-23T15-09-54.923Z` |

### Повтор после исправления Classic KQL на `074a1d0`

Прогоны выполнены последовательно на VictoriaLogs `v1.54.0`. Фикстура Classic KQL задаёт одинаковый `index.query.default_field` на обоих стендах. Исходные данные и ожидаемые ID сохранены.

| Кейс | Эталон | Адаптер | Отчёт в `var/compatibility/` |
|---|---|---|---|
| `DISC-KQL-BASIC` | 14 из 14 | 14 из 14 | `2026-11-23T15-25-36.179Z` |
| `DISC-KQL-COMPOSITION` | 3 из 3 | 3 из 3 | `2026-11-23T15-26-17.454Z` |
| `DISC-KQL-EXISTS` | 8 из 8 | 8 из 8 | `2026-11-23T15-26-30.464Z` |
| `DISC-TIME-RELATIVE` | 2 из 2 | 2 из 2 | `2026-11-23T15-27-08.997Z` |
| `pr` | 3 из 3 | 3 из 3 | `2026-11-23T15-27-20.293Z` |

Go unit-тесты с `-race -cover` прошли, включая проверку полей по умолчанию во вложенном `bool` и точного значения многословного `term`.

### Сортировка и серверная пагинация на `e612323`

На чистой ревизии `e61232365c0bcf15e0995a31c7f7ee042343b6f1` четыре кейса запущены через `case <ID>` в порядке ниже, с одним Compose-проектом и VictoriaLogs `v1.54.0`. Для первых трёх кейсов запущены REST-бэкенды. Kibana и Playwright использованы для последнего кейса. Повтор подтвердил прежние расхождения. Исходные проверки и фикстуры сохранены.

| Кейс | Эталон | Адаптер | Отчёт в `var/compatibility/` |
|---|---|---|---|
| `ES-SORT-DATE-NANOS` | 4 из 4 запросов | 0 из 4. Порядок при `asc` расходится, ключи `sort` отсутствуют, включая числовой тай-брейк | `2026-11-23T18-16-42.442Z` |
| `P0-ES-PAGE` | 4 из 4 страниц | 0 из 4. Повтор записи, отсутствующий `sort`, объект total и генерируемый `_id` | `2026-11-23T18-17-01.835Z` |
| `ES-PAGINATION-EXTENDED` | 17 из 17 запросов | 0 из 17. Смещения, курсоры, collapse и ошибки окна расходятся | `2026-11-23T18-17-07.698Z` |
| `DISC-GRID-LOAD-MORE` | Курсор отправлен, две строки добавлены | Локальная пагинация прошла. Кнопка Load more скрыта из-за отсутствующего курсора | `2026-11-23T18-17-22.037Z` |

### Повторная проверка после исправления пагинации

В рабочем дереве на базе `e612323` адаптер возвращает полный ключ `sort` и использует его в `search_after`. Исправлены сохранение наносекунд, смещения, collapse, проверка окна и целочисленный `total`. Kibana получает курсор из последней загруженной строки.

REST-фикстуры кандидата теперь регистрируют те же типы полей и передают исходный документный ID в поле `_id` при загрузке в VictoriaLogs. Проверка готовности подтверждает сохранение этих ID в VictoriaLogs. Исходные входные значения, REST-утверждения и действия Playwright сохранены. В Go-тесте отключения стриминга размер запроса снижен со 100 000 до 10 000, чтобы уложиться в окно поиска. Тест явно проверяет выбор пути без стриминга.

Финальный прогон выполнен через `case <ID>` на Elasticsearch и Kibana 8.19.25 с VictoriaLogs `v1.54.0`. Go-тесты с `-race -cover` прошли.

| Проверка | Результат на эталоне и кандидате | Каталог с `coverage-report.json` в `var/compatibility/` |
|---|---|---|
| `ES-SORT-DATE-NANOS` | 4 из 4 | `2026-11-23T18-34-16.221Z` |
| `P0-ES-PAGE` | 4 из 4 | `2026-11-23T18-34-27.582Z` |
| `ES-PAGINATION-EXTENDED` | 17 из 17 | `2026-11-23T18-34-32.657Z` |
| `DISC-GRID-LOAD-MORE` | Playwright подтвердил повтор кортежа `grid-03` в `search_after` и догрузку `grid-02`, `grid-01`. Итог — 14 строк. | `2026-11-23T18-34-48.531Z`, `2026-11-23T18-40-07.855Z` |
| `TENANT-MSEARCH` | Совпали два прямых поиска и пакет A → B → A. Отдельный проект с профилем `multi-tenant` и `PROXY_TENANTS` запущен после остановки основного стенда. | `2026-11-23T18-37-56.754Z` |
| `DISC-GRID-SIZE-OPTIONS` | Два разных сохранённых поиска. На Dashboard показано 10 строк с переопределением и 6 строк с размером по умолчанию. | `2026-11-23T18-39-11.891Z` |
| Локальный `pr` | 3 из 3. Прошли `DISC-KQL-STARTER`, `DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM`. | `2026-11-23T18-40-21.517Z` |

В первом финальном `pr` на этапе сохранения поиска на 10 строк `DISC-GRID-SIZE-OPTIONS` получил тайм-аут на эталоне. Трасса показала, что Kibana после перехода по URL в той же вкладке выполнила `rpc/update` для ID поиска с размером по умолчанию. Второй поиск теперь открывается в новой вкладке. Добавлена проверка разных ID. Действия по выбору размера и проверки строк в Discover и Dashboard сохранены. Отчёт с тайм-аутом находится в `var/compatibility/2026-11-23T18-36-18.981Z/`.

### Типы полей и диапазоны Classic KQL на `df4b6dc`

Адаптер собран с чистого `df4b6dc7a3d2f9391c494762d5437946199d7d0b`. На Kibana и Elasticsearch 8.19.25 с VictoriaLogs `v1.54.0` кейсы запущены по одному через `case <ID>`. Для Classic использован Playwright.

| Кейс | Эталон | Адаптер | Каталог с отчётом в `var/compatibility/` |
|---|---|---|---|
| `DISC-SORT-MIXED-DATES` | ID `2, 4, 3, 1`, все четыре дроби с девятью знаками | HTTP 400 `unsupported range operator: format`; порядок и дроби в UI не проверены | `2026-11-23T19-53-42.374Z` |
| `P0-ES-FIELDS` | 2 из 2 | 0 из 2. Нет типов `double` и `long` по индексам, POST возвращает незапрошенный `keyword`. | `2026-11-23T19-54-21.368Z` |
| `DISC-KQL-METADATA` | 9 из 9 выражений, типы совпали со спецификацией | 7 из 9 выражений, типы расходятся. `active:false` даёт верные ID с другим DSL. Для `score:nope` нет типизированной ошибки. | `2026-11-23T19-55-10.186Z` |
| `DISC-KQL-MATCH`, исходная фикстура | 23 из 23 | 11 из 23 с учётом DSL, 13 из 23 по результату или ожидаемой ошибке | `2026-11-23T19-56-35.423Z` |
| `DISC-KQL-MATCH`, фикстура с явными `_id` | 23 из 23 | 12 из 23 с учётом DSL, 14 из 23 по результату или ожидаемой ошибке. `_id:doc-1` возвращает ровно одну запись с исходным `_id=doc-1`. | `2026-11-23T20-02-52.791Z` |
| `DISC-KQL-RANGE` | 27 из 27 | 18 из 27. Для `date_field > 2010-03-06` получены `doc-42` и лишний `doc-1`. Строковые диапазоны и неверные числовые границы расходятся при одинаковом DSL. | `2026-11-23T19-59-14.886Z` |
| Локальный `pr`, исходная фикстура | 3 из 3 | 3 из 3 | `2026-11-23T20-01-21.676Z` |
| Локальный `pr` после изменения фикстуры | 3 из 3 | 3 из 3 | `2026-11-23T20-05-14.573Z` |

Фикстура MATCH теперь загружает явные `_id` в VictoriaLogs, как в эталонном bulk-запросе. Проверка готовности сверяет фактические `_id` с исходными ID документов на обоих стендах. Действия Playwright, тексты KQL, исходные проверки DSL, ID и ошибок сохранены.

Расхождения локализованы в реестре дефектов. `_field_caps` и сортировка используют разные источники типов. Для mixed dates выполнение дополнительно блокирует обработчик `format` у пользовательского поля времени. В RANGE одинаковый DSL для строковой и неверной числовой границы отделяет расхождение выполнения от расхождения метаданных. [Реестр дефектов](compatibility-issues.md)

### Повтор после исправления типов и диапазонов

В рабочем дереве на базе `df4b6dc` объявленные маппинги используются в `_field_caps`, `_mapping`, сортировке и переводе типизированного DSL. `_field_caps` применяет выбор полей для GET и POST и указывает индексы для конфликтующих типов. Перевод запросов учитывает текстовые, строковые, числовые и булевы маппинги. Для диапазонов дат учитываются формат, часовой пояс и date math. Для пользовательских полей дат VictoriaLogs сравнивает значения в хронологически упорядоченном ISO-представлении UTC.

Кандидатские фикстуры регистрируют исходные маппинги. Mixed dates дополнительно проверяет оба типа и списки их индексов перед запуском Playwright. В `P0-ES-FIELDS` удалены дублирующая загрузка в тенант по умолчанию и ожидание кеша после неё. Исходные документы, поисковые выражения и проверки сохранены. `go vet` и Go-тесты с `-race -cover` прошли.

| Финальный кейс | Эталон и адаптер | Каталог в `var/compatibility/` |
|---|---|---|
| `DISC-SORT-MIXED-DATES` | ID `2, 4, 3, 1`, все четыре дроби с девятью знаками | `2026-11-23T21-53-22.300Z` |
| `P0-ES-FIELDS` | 2 из 2 REST-запросов | `2026-11-23T21-53-59.377Z` |
| `DISC-KQL-METADATA` | 9 из 9 выражений и точные типы | `2026-11-23T21-54-09.434Z` |
| `DISC-KQL-MATCH` | 23 из 23 выражений | `2026-11-23T21-54-32.008Z` |
| `DISC-KQL-RANGE` | 27 из 27 выражений | `2026-11-23T21-55-08.821Z` |
| `ES-SORT-DATE-NANOS` | 4 из 4 запросов | `2026-11-23T21-55-50.045Z` |
| `P0-ES-PAGE` | 4 из 4 страниц | `2026-11-23T21-55-59.037Z` |
| `ES-PAGINATION-EXTENDED` | 17 из 17 запросов | `2026-11-23T21-56-05.395Z` |
| `DISC-GRID-LOAD-MORE` | Playwright подтвердил курсор и догрузку двух строк | `2026-11-23T21-56-17.227Z` |
| Локальный `pr` | 3 из 3 | `2026-11-23T21-56-31.155Z` |

Все повторы выполнены последовательно. Перед итоговым прогоном предыдущий Compose-проект остановлен.

### Маски, пустые значения и Dashboard на `e40cb48`

На чистом `e40cb483145013c7bd1e210bebf6fe3345539e3e` четыре кейса запущены по одному через `case <ID>`. Playwright использован на обоих стендах с Kibana и Elasticsearch 8.19.25 и VictoriaLogs `v1.54.0`.

| Кейс | Эталон | Адаптер с исходной фикстурой | Каталог в `var/compatibility/` |
|---|---|---|---|
| `DISC-KQL-WILDCARDS` | 10 из 10 | 8 из 10. Буквальная звёздочка исправлена. Маска с обратной косой получает ошибку VictoriaLogs, а `ext*:jpg` строит `term` вместо `match`. | `2026-11-23T22-10-56.521Z` |
| `DISC-KQL-PRESENCE` | 5 из 5 | 2 из 5. Dotted-поле и неизвестное поле совпали. Пустая строка сливается с `null` и отсутствующим значением. | `2026-11-23T22-11-53.042Z` |
| `P0-DASH-FILTER` | Прошёл | Прошёл. Сектор `48860` исключён, сохранённый фильтр оставляет только `4886` с двумя событиями. Тип `bytes` на кандидате ещё `keyword`. | `2026-11-23T22-13-07.583Z` |
| `P0-DASH-TIME` | Обе ветки прошли | Сохранённый поиск показывает 12 строк, затем пустую таблицу без ошибок. Pie заблокирована типом `keyword` у `memory`. | `2026-11-23T22-13-38.588Z` |

В повторе кандидат получает те же маппинги, что эталон. Для двух Dashboard-кейсов выделены отдельные логические индексы, чтобы их маппинги не перекрывали друг друга в `logs`. Документы, временные окна, пользовательские действия, ожидаемые ID и утверждения сохранены. В PRESENCE отчёт дополнен прямым чтением четырёх записей из VictoriaLogs с фиксацией наличия поля `present`.

| Повтор с одинаковыми маппингами | Эталон | Адаптер | Каталог в `var/compatibility/` |
|---|---|---|---|
| `DISC-KQL-WILDCARDS` | 10 из 10 | 10 из 10. Подтверждены оба режима leading wildcard. | `2026-11-23T22-15-29.414Z` |
| `DISC-KQL-PRESENCE` | 5 из 5 | 2 из 5. Прямой ответ VictoriaLogs подтвердил, что поле у пустой строки, `null` и пропущенного значения отсутствует ещё до форматтера. | `2026-11-24T07-04-47.764Z` |
| `P0-DASH-FILTER` | Прошёл | Прошёл с `bytes: long`. После сохранения и открытия остался только сектор `4886` с двумя событиями. | `2026-11-24T07-05-33.684Z` |
| `P0-DASH-TIME` | Обе ветки прошли | Histogram с `memory: double` показывает 10 секторов. Сохранённый поиск переходит с 12 строк на пустую таблицу. | `2026-11-24T07-05-51.947Z` |
| Локальный `pr` | 3 из 3 | 3 из 3 | `2026-11-24T07-06-22.489Z` |

Во всех случаях одновременно работал один Compose-проект с одним прогоном. После локального `pr` стенд остановлен.

### Повтор после поддержки явно пустых строк

Коллектор передаёт в `_kvl_empty_fields` имена полей с явным `""`. Адаптер использует их для `exists` и точного поиска и восстанавливает строки в `_source`. Уже записанные логи без отметок сохраняют представление VictoriaLogs. [Контракт загрузки](../../API.md#empty-keyword-strings)

Фикстура PRESENCE добавляет отметку только для исходной записи `empty`. Прямой запрос к VictoriaLogs проверяет эту отметку. Поиск через адаптер проверяет восстановленное значение и отсутствие служебного поля в `_source`. Исходные пять выражений и ожидаемые ID сохранены.

| Кейс | Результат на обоих стендах | Каталог в `var/compatibility/` |
|---|---|---|
| `DISC-KQL-PRESENCE` | 5 из 5 | `2026-11-24T07-12-19.320Z` |
| `DISC-KQL-EXISTS` | 8 из 8 | `2026-11-24T07-12-45.085Z` |
| `DISC-KQL-METADATA` | 9 из 9 и точные типы | `2026-11-24T07-13-05.489Z` |
| `DISC-KQL-WILDCARDS` | 10 из 10 | `2026-11-24T07-13-27.680Z` |
| Локальный `pr` | 3 из 3 | `2026-11-24T07-13-55.141Z` |

`go vet` и Go-тесты с `-race -cover` прошли после остановки единственного Compose-проекта.

### Агрегации A1–A3 на `3d7c19e`

Сначала девять запрошенных кейсов запущены по одному через `case <ID>` на чистом `3d7c19ec4a66f888f191f8c1fdec811bf9ed5aca`. Эталон прошёл все девять. Два кейса полностью совпали и семь подтвердили расхождения. Для `DISC-AGG-BREAKDOWN` использован Playwright.

В повторе общая REST-фикстура регистрирует кандидату те же маппинги, что у эталона. Проверки загрузки исходных значений продолжают сверять сырые строки VictoriaLogs, включая JSON-массивы composite. Данные, запросы, утверждения, действия Playwright и проверка легенды `Other` сохранены.

| Кейс | Результат кандидата | Исходный и финальный каталоги в `var/compatibility/` |
|---|---|---|
| `A1-AGG-FIXED-TZ` | 0 из 2. Одна корзина по времени приёма вместо трёх по полю `date`. | `2026-11-24T07-30-47.676Z`, `2026-11-24T07-35-07.099Z` |
| `A1-AGG-DST` | 0 из 2. Один UTC-бакет с 6 строками вместо двух локальных бакетов. | `2026-11-24T07-31-01.050Z`, `2026-11-24T07-35-22.691Z` |
| `A1-AGG-EXTENDED-BOUNDS` | 0 из 2. Нет пустых бакетов и меток в формате `yyyy-MM-dd`. | `2026-11-24T07-31-07.281Z`, `2026-11-24T07-35-30.533Z` |
| `A2-AGG-TERMS-BASIC` | Целый `total=3`, точные ключи и counts `abc:2`, `bcd:1`. | `2026-11-24T07-31-13.073Z`, `2026-11-24T07-35-36.691Z` |
| `A2-AGG-TERMS-ORDER` | 0 из 6. Порядок по частоте, нет нулевой корзины и `sum_other_doc_count`. | `2026-11-24T07-31-19.807Z`, `2026-11-24T07-35-43.773Z` |
| `A2-A3-AGG-TERMS-SUBAGG` | 0 из 2. Дочерние максимум и count верны для каждого возвращённого ключа. В запросе `size: 1` выбрана `sheep: 3` вместо `cow: 7`. | `2026-11-24T07-31-26.445Z`, `2026-11-24T07-35-50.625Z` |
| `DISC-AGG-BREAKDOWN` | Легенда без `Other`. Фильтр `png` прошёл и оставил `breakdown-9`, `breakdown-8`. | `2026-11-24T07-31-37.843Z`, `2026-11-24T07-35-57.525Z` |
| `A3-AGG-AVG-FILTERED` | Оба средних равны 101, три документа и целый `total=3`. | `2026-11-24T07-33-26.038Z`, `2026-11-24T07-36-54.211Z` |
| `A3-AGG-COMPOSITE-AFTER` | 0 из 3. `total=6` совпадает, фиксированный курсор даёт пустую страницу, а возвращённый курсор содержит массив в виде строки. | `2026-11-24T07-33-38.808Z`, `2026-11-24T07-37-01.005Z` |
| `A3-AGG-DERIVATIVE` | Регрессионный контроль прошёл на обоих стендах. | `2026-11-24T07-37-08.617Z` |
| Локальный `pr` | 3 из 3 на обоих стендах, включая накопленную сумму. | `2026-11-24T07-33-46.129Z`, `2026-11-24T07-37-14.465Z` |

Результаты девяти кейсов совпали между исходным и финальным прогонами. Второй стенд запущен после остановки первого, каждый кейс выполнен последовательно. [Дефекты, diff и команды повтора](compatibility-issues.md#a1-agg-01--build-date-histograms-from-the-requested-field-and-calendar)

### Повтор после исправления агрегаций

Адаптер использует запрошенное поле даты, применяет часовой пояс и смещение при округлении, форматирует метки и заполняет расширенные границы. Terms учитывает порядок и минимум документов и сообщает `sum_other_doc_count`. Composite без дочерних агрегаций разворачивает массивы, исключает неполные ключи по умолчанию и применяет курсор к типизированным ключам. Маппинги предыдущего повтора и исходные проверки сохранены. [Поддерживаемые варианты API](../../API.md#aggregation-coverage)

`go vet` и Go-тесты с `-race -cover` прошли перед финальным сравнительным прогоном.

| Кейс | Эталон и адаптер | Каталог в `var/compatibility/` |
|---|---|---|
| `A1-AGG-FIXED-TZ` | 2 из 2. Три ключа и метки для UTC и Berlin. | `2026-11-24T07-55-07.530Z` |
| `A1-AGG-DST` | 2 из 2. Границы на переходе DST, counts `[1,5]` и `[2,4]`. | `2026-11-24T07-55-26.066Z` |
| `A1-AGG-EXTENDED-BOUNDS` | 2 из 2. Метки `yyyy-MM-dd` и пять нулевых бакетов при пустой выборке. | `2026-11-24T07-55-33.344Z` |
| `A2-AGG-TERMS-BASIC` | Целый `total=3`, `abc:2` и `bcd:1`. | `2026-11-24T07-55-40.008Z` |
| `A2-AGG-TERMS-ORDER` | 6 из 6. Оба порядка, минимальные и нулевые counts, `sum_other_doc_count`. | `2026-11-24T07-55-47.693Z` |
| `A2-A3-AGG-TERMS-SUBAGG` | 2 из 2. Дочерний максимум выбирает `cow` с `max=7`. | `2026-11-24T07-55-55.961Z` |
| `DISC-AGG-BREAKDOWN` | Playwright подтвердил запрос `other-filter`, легенду `jpg/css/png/Other` и ID `breakdown-9`, `breakdown-8` после фильтра. | `2026-11-24T07-56-04.021Z` |
| `A3-AGG-AVG-FILTERED` | Оба средних 101 и целый `total=3`. | `2026-11-24T07-56-43.355Z` |
| `A3-AGG-COMPOSITE-AFTER` | 3 из 3. После `{long:20,kw:"foo"}` получены `100` и `1000` с точными counts. | `2026-11-24T07-56-50.300Z` |
| `A3-AGG-DERIVATIVE` | Производная совпала с исходным допуском. | `2026-11-24T07-56-57.167Z` |
| `P0-DASH-FILTER` | После сохранения и открытия остался сектор `4886` с двумя событиями. | `2026-11-24T07-57-03.895Z` |
| `P0-DASH-TIME` | Десять секторов и переход сохранённого поиска с 12 строк на пустую таблицу. | `2026-11-24T07-57-23.385Z` |
| Локальный `pr` | 3 из 3, включая накопленную сумму. | `2026-11-24T07-57-55.845Z` |

Все девять целевых кейсов прошли. Прогоны выполнены последовательно, одновременно работал один Compose-проект.

### Короткий REST-повтор P0 на `f6bcdef`

Проверки запущены через `case <ID>` на чистом `f6bcdef894d47e7baaeb645a7adedd0b58e9df41`. Для `P0-ES-MULTI` использован отдельный свежий Compose-проект. После каждого прогона стенд остановлен.

| Кейс | Результат кандидата | Каталог в `var/compatibility/` |
|---|---|---|
| `P0-ES-BOOL` | Исходная фикстура даёт `[1,1,1,1]` вместо `[1,0,1,0]` и генерируемый ID. С исходным `_id` прошли оба положительных запроса, отрицательные расходятся. | `2026-11-24T08-00-50.953Z`, `2026-11-24T08-02-17.332Z` |
| `P0-ES-TIME` | Оба повтора дали HTTP 200 и `total=0`. В контрольном повторе адаптеру передан и проверен тот же маппинг `dt: date`. | `2026-11-24T08-01-04.059Z`, `2026-11-24T08-02-32.094Z` |
| `P0-ES-MULTI` | 4 из 5 частей. Единственное расхождение — успешный пустой ответ для `index_3` вместо ошибки отсутствующего индекса. | `2026-11-24T08-01-28.079Z` |

В общей фикстуре BOOL/TIME служебный дубликат ID заменён на исходный `_id`, который теперь проверяется и при чтении из VictoriaLogs. Запросы и исходные утверждения сохранены.

### Повтор после исправлений BOOL и MULTI

Кейсы запущены на рабочем дереве поверх `f6bcdef`. Все перечисленные проверки прошли на обоих стендах.

| Кейс | Сравнение | Каталог в `var/compatibility/` |
|---|---|---|
| `P0-ES-BOOL` | Totals `[1,0,1,0]`, исходный `_id=1` в обоих положительных ответах | `2026-11-24T08-48-58.039Z` |
| `P0-ES-TIME` | HTTP 200 и `total=0` для двух непересекающихся диапазонов | `2026-11-24T08-49-13.060Z` |
| `P0-ES-MULTI` | Totals `2, 1, 1`, затем ошибка для `index_3`, затем total `4`. Свежий проект с REST-бэкендами. | `2026-11-24T08-45-20.859Z` |
| `TENANT-MSEARCH` | Точные ID и totals для прямых запросов и пакета A → B → A. Отдельный профиль с `PROXY_TENANTS`. | `2026-11-24T08-45-59.490Z` |
| `DISC-KQL-BASIC` | Исходные KQL-выражения и ожидаемые ID в Classic Discover через Playwright | `2026-11-24T08-49-19.633Z` |
| Локальный `pr` | `DISC-KQL-STARTER`, `DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM` | `2026-11-24T08-49-50.922Z` |
| `DASH-SAVED-SEARCH-STARTER` | Панель сохранённого поиска в Dashboard показывает нужные события и пустой результат за пределами временного окна. Отдельный прогон через Playwright. | `2026-11-24T08-51-49.362Z` |

Использована описанная выше фикстура BOOL/TIME. Проверки и фикстура MULTI сохранены. Одновременно работал один Compose-проект с одним прогоном. После проверок стенды остановлены.

### Повтор Lens на `3d64176`

На чистом `3d641769ca94e205adebf1ec61a25129816bb1d0` эталон прошёл оба кейса. В фикстурах кандидата отсутствовали те же объявления типов, которые применялись на эталоне.

| Кейс | Расхождение чистого прогона | Каталог в `var/compatibility/` |
|---|---|---|
| `P1-DASH-LENS-BY-VALUE` | `bytes` определился как `keyword` вместо `long`. Lens сообщил `Field bytes is of the wrong type` и заблокировал сохранение treemap и pie. | `2026-11-24T09-34-48.140Z` |
| `P1-DASH-PANEL-TIME` | `bytes` и `ip` определились как `keyword` вместо `long` и `ip`. Бейдж сохранился после повторного открытия и исчез после отключения периода. Ошибка типа `bytes` заблокировала проверку пустого состояния и восстановленного XY-графика в обеих ветках. | `2026-11-24T09-36-03.461Z` |

Оба кейса теперь используют `prepareMappedUI`, который регистрирует маппинг на кандидате и проверяет точные типы через `_field_caps`. В BY-VALUE для Data View указан конкретный индекс фикстуры `compat-dashboard-pie`. События, действия и UI-утверждения сохранены.

| Кейс | Повтор с исправленной фикстурой | Каталог в `var/compatibility/` |
|---|---|---|
| `P1-DASH-LENS-BY-VALUE` | Оба стенда прошли. Treemap и pie сохраняются, после каждого сохранения остаётся одна панель, pie отображается. | `2026-11-24T09-38-32.369Z` |
| `P1-DASH-PANEL-TIME` | Эталон прошёл. Кандидат возвращает HTTP 400 для `date_histogram` с дочерним `avg(bytes)` при `Africa/Abidjan`. В ветке by value Playwright не нашёл действие клонирования. В ветке by reference бейдж сохраняется, но пустое состояние и восстановленный XY-график не отображаются. | `2026-11-24T09-39-42.999Z` |
| Локальный `pr` | Все три проверки прошли на обоих стендах. | `2026-11-24T09-40-47.648Z` |

Кейсы выполнены последовательно, по одному прогону на Compose-проект. После проверок стенды остановлены.

### Повтор после исправления группировки дат Lens

На рабочем дереве поверх `3d64176` кейс `P1-DASH-PANEL-TIME` прошёл
на обоих стендах. В ветках by value и by reference бейдж локального периода
сохранился после открытия, пустое состояние отобразилось, а отключение
локального периода восстановило XY-график без ошибок поиска. Отчёт в
`var/compatibility/2026-11-24T09-56-05.551Z/`.

| Регрессия | Результат | Каталог в `var/compatibility/` |
|---|---|---|
| `P1-DASH-LENS-BY-VALUE` | Treemap и pie сохраняются с одной панелью на обоих стендах. | `2026-11-24T09-57-08.441Z` |
| `A1-AGG-FIXED-TZ` | Точные ключи, метки и счётчики бакетов совпали. | `2026-11-24T09-57-37.641Z` |
| `A1-AGG-DST` | Календарные бакеты при переходе на летнее время совпали. | `2026-11-24T09-57-44.008Z` |
| Локальный `pr` | Все три проверки прошли на обоих стендах. | `2026-11-24T09-57-50.687Z` |

### Контрольный цикл после Lens на `6a4864b`

Основной стенд собран из рабочего дерева поверх `3d64176` с исправлением Lens. Во время прогона эти изменения вошли в `6a4864be0530360a657c7933d3422b8d7f27b58d`. Отдельный стенд multi-tenant собран из чистого `6a4864b`. Слои образов адаптера и раннера в обоих проектах совпали. В метаданных отчётов сохранена ревизия `3d64176` с пометкой о правках Lens, заданная в начале цикла.

| Проверка | Итог на эталоне и кандидате | Каталог в `var/compatibility/` |
|---|---|---|
| Локальный `pr` | Прошли `DISC-KQL-STARTER`, `DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM`. | `2026-11-24T10-00-57.585Z` |
| `CLASSIC-HISTOGRAM` | Обе ветки прошли. Совпали окно после клика, 12 ID и локальная пагинация. | `2026-11-24T10-02-05.193Z` |
| `DISC-GRID-LOAD-MORE` | Совпали курсор `search_after` и добавленные строки `grid-02`, `grid-01`. | `2026-11-24T10-02-33.728Z` |
| `DASH-SAVED-SEARCH-STARTER` | Сохранённый поиск показал `event-3`, `event-2`, пустую панель вне заданного окна и те же ID после открытия. | `2026-11-24T10-02-48.094Z` |
| `TENANT-MSEARCH` | Совпали два прямых поиска и пакет A → B → A с `total=1` для каждого элемента. | `2026-11-24T10-03-24.214Z` |

Основные проверки выполнены последовательно на одном стенде. Профиль `multi-tenant` с `PROXY_TENANTS` запущен после его остановки. Оба Compose-проекта остановлены после цикла.

### Предрелизная проверка сохранности на `39f54c1`

На чистом `39f54c1fe47f3004702bf31195df0b6e6175166b` обе фазы штатного
`node tests/compatibility/restart-stack.mjs` прошли на эталоне и кандидате.
Docker подтвердил замену контейнеров Elasticsearch и адаптера с сохранением
именованных томов. Экспорт до и после замены сохранил ID и цепочку ссылок
`compat-restart-dashboard` → `compat-restart-search` → `compat-logs`.
Dashboard и Discover показали `event-3`, `event-2` в том же порядке.
После замены проверка только читала сохранённые объекты и события.

| Фаза | Результат | Каталог в `var/compatibility/` |
|---|---|---|
| `SAVED-OBJECTS-BEFORE-RESTART` | Прошла на обоих стендах. | `2026-11-24T10-17-34.840Z` |
| `SAVED-OBJECTS-AFTER-RESTART` | Прошла на обоих стендах. Экспортированные ссылки совпали с первой фазой. | `2026-11-24T10-18-30.595Z` |

Проект `kvl-restart-78df69ae` остановлен. Тома сохранены для анализа.

## Визуальные фильтры Discover

`DISC-FILTER-EDITOR-MESSAGES` прошёл **12 из 12 проверок** на Kibana и
Elasticsearch 8.19.25 и на Kibana 8.19.25 с адаптером и VictoriaLogs v1.54.0.
Использован редактор **Add filter** из [Discover FTR](https://github.com/elastic/kibana/blob/v8.19.25/src/platform/test/functional/apps/discover/group5/_filter_editor.ts#L52).
Варианты с двумя значениями, отрицание и точные результаты проверены на новой
фикстуре из пяти сообщений. На кандидате `_msg` определяется автоматически.
Отчёт с ID, `total`, типами полей и фактическим DSL находится в
`var/compatibility/2026-11-24T14-05-50.283Z/`.

`Bootstrap` ниже означает фразу `Bootstrap broker localhost:9092`, `OOM` —
`container terminated reason=OOMKilled`. Обе фразы находятся внутри длинных
сообщений. Другой порт и переставленные слова служат отрицательными примерами.

| Поле и оператор | Значения | Результат на обоих стендах |
|---|---|---|
| `_msg IS` | Bootstrap | 1, только `bootstrap` |
| `_msg IS ONE OF` | Bootstrap | 1, только `bootstrap` |
| `_msg IS ONE OF` | Bootstrap, OOM | 2, `bootstrap` и `oom` |
| `_msg IS NOT` | Bootstrap | 4, все кроме `bootstrap` |
| `_msg IS NOT ONE OF` | Bootstrap | 4, все кроме `bootstrap` |
| `_msg IS NOT ONE OF` | Bootstrap, OOM | 3, все кроме `bootstrap` и `oom` |
| `_msg EXISTS` / `DOES NOT EXIST` | — | 5 / 0, поле есть у всех сообщений |
| `details EXISTS` / `DOES NOT EXIST` | — | 2 / 3, в трёх сообщениях поле отсутствует |
| `details IS NOT` | Полное значение из `bootstrap` | 4, включая другую строку с `details` и три строки без него |
| `details IS` | Только начало полного значения | 0, `details` имеет тип `keyword` |

После введения автосхемы `DISC-FILTER-EDITOR-MESSAGES` прошёл **13 из 13**
на обоих стендах. Для `details IS` фраза `Broker connection` находит
`bootstrap`, для `details.keyword IS` та же фраза не находит совпадений.
Точное отрицание по полному значению проверяется на `details.keyword`.
Отчёт находится в `var/compatibility/2026-11-24T15-20-12.302Z/coverage-report.json`.

`DISC-SIDEBAR-MULTI-FIELD` прошёл на тех же версиях. Для
`container.labels.sage_env` оба стенда показали 66,7% и 33,3% по трём
записям. **+** оставил `sage-2` и `sage-1`, **−** оставил `sage-regress`.
Оба фильтра использовали `container.labels.sage_env.keyword`. При расширении
окна в Discover видны семь исходных записей, а фильтр `exists` по `.keyword`
оставляет пять. Строки длиной 257 единиц UTF-16 исключены и для ASCII, и для
строки с эмодзи. Отчёт с запросами и точными ID находится в
`var/compatibility/2026-11-24T14-54-26.678Z/coverage-report.json`.
Повтор после введения автосхемы тоже прошёл на обоих стендах
(`var/compatibility/2026-11-24T15-21-20.606Z/coverage-report.json`).
Отдельная загрузка предоставленной схемы в тестовый индекс подтвердила
129 полей `.keyword` в `_field_caps`, включая `container.labels.sage_env.keyword`.

`DISC-SIDEBAR-INFERRED-MULTI-FIELD` прошёл на обеих сторонах без загрузки
маппинга на адаптер. Доли и результаты **+ / −** совпали. `exists` на
автоматическом `.keyword` вернул все семь строк, включая длинные значения.
Отчёт находится в `var/compatibility/2026-11-24T15-19-02.162Z/coverage-report.json`.
На чистом стенде прошли все три сценария `pr`. Обычные сравнительные
сценарии используют схему эталона на обеих сторонах, а тесты автосхемы
запускают кандидат без неё. Отчёт `pr` находится в
`var/compatibility/2026-11-24T15-23-29.814Z/coverage-report.json`.

### Предрелизное сравнение без явного маппинга на `461d42b`

Через Playwright сравнили `5bd064d` и `461d42b` на одном снимке данных
Kitoria и отдельных копиях базы сохранённых объектов. В исходной базе
проверили отсутствие объявленных маппингов логов. В снимке VictoriaLogs
24 000 событий. Обе сборки проверены последовательно в одном тестовом
Compose-проекте.

| Проверка | Предыдущая и текущая сборки |
|---|---|
| Сохранённый Discover-поиск `testtt` | Сохранили исходные фильтры по `_msg` и `level`. Совпали `total=3773`, первые 10 видимых строк и порядок 500 `_id` из первого поискового ответа. |
| Временный Dashboard на тех же данных | Создан для проверки, поскольку сохранённых Dashboard в снимке не нашли. При KQL `level: "error" and service: "gateway"` Lens показал 863 события на обеих сборках, столько же вернул прямой запрос в VictoriaLogs. В панели сохранённого поиска совпали первые 10 видимых строк и порядок 500 `_id`. |
| `_field_caps` без объявленного маппинга | У `_msg`, `level` и `service` тип изменился с `keyword` на `text` с доступным подполем `.keyword`. Результаты проверенных фильтров совпали. |

Сводка и наблюдения обеих сборок находятся в `var/release-save-control/evidence/`.
Тестовый стенд остановлен.

### § 3.3. Ограниченная сортированная страница Discover

Проверка `adapter-specific` на рабочем дереве поверх `d1eb12a`, VictoriaLogs
1.54.0. На старом коде Go-тест `TestDiscoverTimePageBoundsVictoriaLogsHits`
записал `limit=0` на 50 и 500 совпадениях при размере страницы 3. Старый образ
из чистого `d1eb12a` также провалил проверку объёма с ошибкой
`unbounded VictoriaLogs query`.

На фикстурах с 2 001 и 24 001 совпадением размер страницы равен 25. В таблице
указаны число запросов, строки, несжатые байты от VictoriaLogs и медиана
времени ответа клиенту в мс. По одной паре запросов на прогрев, затем по три
пары последовательно. Сравнение использовало один экземпляр VictoriaLogs и
одинаковые фильтры и окна. Время дано для этого стенда без порога.

| Совпадения | Страница | Старый адаптер | Новый адаптер | Нативный VictoriaLogs |
|---|---|---|---|---|
| 2 001 | Первая | 1 / 2 001 / 990 946 / 21,12 | 1 / 26 / 12 923 / 4,28 | 1 / 25 / 12 426 / 3,32 |
| 2 001 | Следующая | 1 / 2 001 / 990 946 / 22,54 | 2 / 27 / 13 416 / 5,23 | 1 / 25 / 12 423 / 3,87 |
| 24 001 | Первая | 1 / 24 001 / 11 964 482 / 217,33 | 1 / 26 / 12 998 / 9,16 | 1 / 25 / 12 498 / 5,22 |
| 24 001 | Следующая | 1 / 24 001 / 11 964 482 / 232,05 | 2 / 27 / 13 497 / 9,88 | 1 / 25 / 12 498 / 7,76 |

Замер обычных страниц выполнен с `track_total_hits: false`. Отдельные
запросы проверили точный `total/relation` первой и следующей страниц,
`size: 0` без чтения событий и счётчики гистограммы по исходному окну.
Группа из 11 одинаковых наносекундных timestamp при размере страницы 4
пройдена до пустой страницы. ID, порядок, значения `sort` и повтор курсора
совпали со старым адаптером. Локальный Go-тест также сравнивает порядок для
разных наносекунд внутри одной миллисекунды типа `date`.

На этом этапе оптимизированный путь покрывал сортировку `@timestamp desc` с `_doc` и
`from=0`, без `collapse`, с однозначным форматом временного курсора.
Пограничная временная группа читается целиком, поэтому очень большая
группа может дать больше строк, чем размер страницы. `asc`, offset,
collapse и другие сортировки используют прежний путь.

Команды сборки старого образа, прогона и очистки приведены в
[Testing](TESTING.md#discover-page-traffic). Режим старого адаптера
`traffic run -T --no-deps --rm --entrypoint node checks /tests/discover-page-perf.mjs --baseline-only`
завершился кодом 1. Полное сравнение той же командой без `--baseline-only`
прошло с кодом 0. Отчёты `discover-page-performance.json` находятся в
`var/compatibility/2026-11-30T19-32-18.449Z/` и
`var/compatibility/2026-11-30T19-33-58.570Z/`.

| Проверка через `traffic run -T --no-deps --rm checks` | Результат на эталоне и кандидате | Каталог в `var/compatibility/` |
|---|---|---|
| `case P0-ES-PAGE` | Прошла. | `2026-11-30T19-34-27.758Z` |
| `case ES-PAGINATION-EXTENDED` | Прошла, включая offset и collapse. | `2026-11-30T19-34-47.135Z` |
| `case ES-SORT-DATE-NANOS` | Прошла. | `2026-11-30T19-34-59.172Z` |
| `case DISC-GRID-LOAD-MORE` | Прошла. Первая порция из 12 прочитала 13 строк, догрузка двух строк прочитала 3, итог 14. Локальное листание без нового поиска. | `2026-11-30T19-35-07.307Z` |
| `case CLASSIC-HISTOGRAM` | Прошла в обеих ветках. Совпало окно после клика по бакету. | `2026-11-30T19-35-20.863Z` |
| `pr` | Все три проверки прошли. | `2026-11-30T19-35-48.946Z` |

Проверки Compose выполнены последовательно в одном изолированном проекте,
проект остановлен. `go vet` и `go test -race -cover` для корневого пакета,
`./cmd/...` и `./internal/...` прошли.

### Общий локальный прогон 30 ноября 2026 года

На `d1eb12a` с оптимизацией Discover в рабочем дереве прошли **47 из 53**
кейсов совместимости. Отдельно прошли REST (17 из 17), свежий `pr` (3 из 3),
юнит- и интеграционные Go-тесты с `-race`, `go vet` и три теста парсера инвентаря.
Проверки пагинации, трафика Discover, Dashboard и сохранности после рестарта прошли.

- `DISC-KQL-MATCH` и `DISC-KQL-RANGE` остановились при подготовке фикстур даже на свежих стендах. Объявлен `event_id: keyword`, а проверка требует `text`.
- Четыре кейса ES|QL прошли на эталоне и упали на кандидате при выполнении запросов или проверке выдачи. [В повторе 1 декабря все четыре прошли](#повтор-esql-1-декабря-2026-года).

Отчёты `starter`, свежего `pr` и замера трафика сохранены в
`var/compatibility/2026-11-30T19-49-54.150Z/`,
`var/compatibility/2026-11-30T20-10-42.671Z/` и
`var/compatibility/2026-11-30T20-23-28.073Z/`. Стенды запускались
последовательно и остановлены.

### Повтор после исправления фикстур MATCH и RANGE

MATCH и RANGE используют `prepareMappedUI` для регистрации схемы и проверки
объявленных типов через `_field_caps`. Исходные маппинги, настройки поиска и
проверки KQL сохранены. На рабочем дереве поверх `d1eb12a` прошли оба стенда.

| Кейс | Результат | Каталог в `var/compatibility/` |
|---|---|---|
| `DISC-KQL-MATCH` | 23 из 23 выражений | `2026-11-30T20-45-14.834Z` |
| `DISC-KQL-RANGE` | 27 из 27 выражений | `2026-11-30T20-46-24.790Z` |
| `DISC-SIDEBAR-INFERRED-MULTI-FIELD` | Автоопределение `text` и `.keyword` прошло в отдельном проекте | `2026-11-30T20-47-25.371Z` |
| `starter` | 41 из 41, включая MATCH и RANGE | `2026-11-30T20-48-22.032Z` |

Compose-проекты запускались последовательно и остановлены.

### Повтор ES|QL 1 декабря 2026 года

Все четыре кейса прошли через `case <ID>` на Elasticsearch и адаптере
с рабочими правками поверх `000d0fc`. Go-набор с `-race -cover` прошёл.

| Кейс | Отчёт в `var/compatibility/` |
|---|---|
| `P1-DISC-ESQL` | `2026-12-01T07-43-44.457Z` |
| `P1-ESQL-FILTER` | `2026-12-01T07-45-11.523Z` |
| `DISC-ESQL-PAGINATION` | `2026-12-01T07-45-16.436Z` |
| `DISC-ESQL-HISTOGRAM-TIME-PARAMS` | `2026-12-01T07-45-32.552Z` |

Браузерные фикстуры используют одинаковые явные маппинги на обоих стендах.
Индекс с пользовательским `timestamp` изолирован в тенанте `37:1` через
ES|QL override. Действия Playwright и исходные утверждения сохранены,
включая одну подсветку на каждую ошибку и точные ID в таблицах. В Go-тесте
тип `@timestamp` проверяется как `datetime` по формату ответа ES|QL.

Адаптер передаёт стадии по порядку, возвращает завершённую таблицу на верхнем
уровне и переводит параметры времени и бакеты `DATE_TRUNC`. Исправлен
холодный запуск REST-фильтра, при котором `match: value12` захватывал
`value120`–`value129` и давал `1257` вместо `12`. В редакторе устранён
лишний маркер неизвестного индекса за счёт объявленных маппингов в
`_resolve/index`. ES|QL по-прежнему поддерживается частично.
[Ограничения API](../../API.md#esql-limitations)

### Регрессии Discover и Search после ES|QL

На той же сборке стандартный `pr` прошёл 3 из 3. Сравнительные кейсы
ниже прошли на обоих стендах. Для `P0-ES-MULTI` использован отдельный
свежий REST-проект, чтобы исходный запрос по всем индексам видел только
четыре записи фикстуры. `TENANT-MSEARCH` прошёл отдельно с
`PROXY_TENANTS` в профиле multi-tenant. Compose-стенды запускались
по одному и остановлены.

| Проверка | Отчёт в `var/compatibility/` |
|---|---|
| `pr` | `2026-12-01T07-46-10.616Z` |
| `P0-ES-BOOL` | `2026-12-01T07-47-45.025Z` |
| `P0-ES-TIME` | `2026-12-01T07-47-48.734Z` |
| `P0-ES-PAGE` | `2026-12-01T07-47-52.280Z` |
| `P0-ES-FIELDS` | `2026-12-01T07-47-55.743Z` |
| `CLASSIC-HISTOGRAM` | `2026-12-01T07-48-02.893Z` |
| `DISC-GRID-LOAD-MORE` | `2026-12-01T07-48-29.260Z` |
| `DASH-SAVED-SEARCH-STARTER` | `2026-12-01T07-48-40.601Z` |
| `P0-ES-MULTI` | `2026-12-01T07-49-15.970Z` |
| `TENANT-MSEARCH` | `2026-12-01T07-49-58.720Z` |

### Дополнительный прогон после исправлений ES|QL

1 декабря на той же сборке прошли **37 из 37** оставшихся автоматизированных
кейсов. В 36 кейсах сравнили оба стенда. `ES-KQL-REST` прошёл на эталоне
согласно своему профилю. Вместе с предыдущим циклом проверены все **53 кейса**
раннера совместимости.

В Classic Discover прошли `MATCH` (23 из 23), `RANGE` (27 из 27),
проверки редактора фильтров, автоопределения `.keyword`, смешанных дат и
расширенной серверной пагинации. Проверка сохранённых объектов прошла до
и после замены бэкендов с прежними томами.

Go-интеграции с `-race` и три теста парсера инвентаря прошли. При 2 001 и
24 001 совпадении замер трафика Discover показал 26 строк
для первой страницы и 27 для следующей в обоих окнах при размере страницы
25 событий. Compose-стенды запускались по одному и остановлены.
[Сводка с отчётами по каждому кейсу](../../../var/compatibility/2026-12-01-esql-followup.md)

### Old → New в Classic Discover

На `71b56ae` до исправления новый Go-тест зафиксировал один запрос к
VictoriaLogs с `limit=0`. После исправления сортировка `@timestamp asc` +
`_doc asc` использует выборку страницы с лимитом. На стыке страниц
адаптер дочитывает временную группу и применяет исходный курсор. Go-набор
с `-race -cover` прошёл, включая сравнение порядка для группы внутри
одной миллисекунды в обоих направлениях.

Playwright нажал **Sort Old-New** в меню колонки, пролистал уже загруженные
строки и нажал **Load more**. Оба стенда показали `grid-01`–`grid-12` и
добавили `grid-13`, `grid-14` через курсор `grid-12`. На кандидате VictoriaLogs
вернула 13 и 3 строки за две порции. [Отчёт Playwright](../../../var/compatibility/2026-12-01T12-26-06.315Z/coverage-report.json)

Замер страницы из 25 событий сравнил сборку с правками поверх `71b56ae`
и `d1eb12a`. В таблице приведены строки, байты без сжатия и медиана трёх
замеров после прогрева. Тест также проверил порядок 15 событий до пустой
страницы с группой из 11 одинаковых наносекундных timestamp, точный
`total` и бакеты гистограммы. [Замер Old-New](../../../var/compatibility/2026-12-01T12-27-39.091Z/discover-page-performance.json)

| Совпадения | Страница | Старый адаптер, строки / байты / мс | Кандидат, строки / байты / мс |
|---|---|---|---|
| 2 001 | Первая | 2 001 / 990 946 / 21,82 | 26 / 12 730 / 7,13 |
| 2 001 | Следующая | 2 001 / 990 946 / 24,86 | 27 / 13 254 / 8,37 |
| 24 001 | Первая | 24 001 / 11 964 482 / 211,62 | 26 / 12 730 / 10,13 |
| 24 001 | Следующая | 24 001 / 11 964 482 / 218,43 | 27 / 13 254 / 11,96 |

| Регрессия | Отчёт в `var/compatibility/` |
|---|---|
| Замер New-Old | `2026-12-01T08-53-12.733Z` |
| `DISC-GRID-LOAD-MORE` | `2026-12-01T08-54-19.509Z` |
| `CLASSIC-HISTOGRAM` | `2026-12-01T08-54-30.723Z` |
| `P0-ES-PAGE` | `2026-12-01T08-54-55.771Z` |
| `ES-PAGINATION-EXTENDED` | `2026-12-01T08-54-59.734Z` |
| `ES-SORT-DATE-NANOS` | `2026-12-01T08-55-08.733Z` |
| `pr`, 3 из 3 | `2026-12-01T12-26-19.756Z` |

Для повторения использованы `case DISC-GRID-LOAD-MORE-OLD-NEW` и
`discover-page-perf.mjs --old-new` на одном стенде с перехватом трафика.
REST-запросы с ненулевым `from`, `collapse` или другими сортировками
читают все совпадения. [Команды запуска](TESTING.md#discover-page-traffic)

## Поля стримов в Discover и KQL

Проверка 4 декабря 2026 г. выполнена на рабочем дереве поверх `93abad9`.
Каждый профиль использовал отдельный тестовый Compose-проект. Команды
запуска приведены в [руководстве по тестам](TESTING.md#stream-fields-in-classic-discover).
[Спецификация реализации](STREAM-FIELDS-SPEC.md)

| Образ | Версия | Digest |
|---|---|---|
| Kibana | 8.19.25 | `sha256:c6750ac07387a705f0bcb5b351ef2192cf8a66c16ad0080f701dc4181a91480c` |
| Elasticsearch | 8.19.25 | `sha256:5bfdf4313b9bc05c0d46fe219d6e67710eb0c7654ed6c275167bdf9beefc56f0` |
| VictoriaLogs | 1.54.0 | `sha256:ee4e820cac3721f5f5d91641b950c22439593adc4224f9655e5333d5a84c1dfe` |
| Playwright | 1.55.1 noble | `sha256:2f29369043d81d6d69a815ceb80760f55e85f5020371ad06a4d996f18503ad1c` |

### Go и запросы адаптера

До реализации трансляции команда
`go test ./internal/proxy -run ^TestStreamFieldsBackendQuery$ -count=1`
завершилась ожидаемым падением. Тест перехватил HTTP-запрос с началом
`* | copy` и обычным фильтром по `app.keyword` после копирования.

Полные прогоны `go test ./... -count=1 -cover` и
`go test ./... -count=1 -cover -race` на Go 1.26.0 прошли.
Команда `go vet ./cmd/... ./internal/...` также прошла.
Тесты проверили варианты DSL, `copy`, потоковый `_search`, `_async_search`
и изоляцию обычных, `global`, `filter` / `filters` и нулевых бакетов.

### REST и историческая запись

Команда `stream run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --rest`
прошла на кандидате `sha256:3d93c3ebd46c1ee395d9768934489dde444db45046622e8c6e14d690c62d8f2e`.
С Elasticsearch сверены 9 поисков, точные ID и totals, страницы 2/2/0
в обоих направлениях через группу равных timestamp, `from`, `collapse`
по физическому полю, гистограмма 1/2/1, фильтрованные и нулевые бакеты,
`global` на 8 событиях при 4 совпадениях, дочерняя агрегация `global`
по тому же полю и соседние элементы `_msearch`. Перехват подтвердил
селектор до `copy` и обычную ветку смешанного `OR`. [Повторный отчёт REST](../../../var/compatibility/2026-12-04T17-43-54.654Z/stream-fields-rest.json)

Команда `stream run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --ingestion-contract`
загрузила две подходящие записи, одна историческая без метки.
Обычный фильтр и адаптер с выключенной настройкой нашли обе записи.
Селектор и адаптер с включённой настройкой нашли только новую.
[Отчёт adapter-specific](../../../var/compatibility/2026-12-04T17-37-00.098Z/stream-fields-ingestion-contract.json)

### Маршрутизация `_msearch` по тенантам

В проекте `kvl-stream-tenants` прошли команды
`stream_tenants run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --tenants`
и `stream_tenants run -T --no-deps --rm checks case TENANT-MSEARCH`.
Запросы A → B → A вернули ожидаемые одиночные ID и totals. Перехват
подтвердил последовательность заголовков `35:1 → 35:2 → 35:1` и селектор
в своей области каждого запроса. Дополнительно проверены `host.name`
и литерал с кавычкой, обратной косой чертой, `|` и символами regexp.
Поле, которое присутствовало только в маршрутизируемом тенанте,
до обнаружения в кэше автосхемы использовало обычный фильтр.
[Отчёт с перехватом](../../../var/compatibility/2026-12-04T17-46-07.712Z/stream-fields-tenants.json) · [TENANT-MSEARCH](../../../var/compatibility/2026-12-04T17-46-20.023Z/coverage-report.json)

### Playwright в Classic Discover

`stream run -T --no-deps --build --rm checks case DISC-STREAM-FIELDS`
прошёл на обеих сторонах. **Top values** агрегировал основное поле `app`.
Точные фильтры по обоим именам дали 14 совпадений, **IS ONE OF** дал
15 с одним селектором `in`, смешанный `OR` дал 15 с обычным фильтром.
Пара `app IS "KEK"` и `_msg IS NOT "timeout"` дала 13 совпадений
через `{app="KEK"} AND NOT "_msg":i("timeout")`.

Первая порция содержала 12 проверенных ID. **Load more** отправил
`search_after` последней видимой строки и добавил оставшиеся два ID.
Гистограмма содержала два бакета по 7. Перехват первого чтения,
запроса пограничной группы и продолжения подтвердил селектор
`{app="KEK"}` во всех трёх запросах.
Повтор в свежем проекте `kvl-stream-fields-final` с финальной сборкой
также прошёл на обеих сторонах. После проверок тестовые проекты удалены
через `down -v`.
Digest платформы кандидата `sha256:24bdacbdfad4beae19bc23ba3e3eca89a6dcaa21ce87c20638ec9ceeed13b38c`.
[Итоговый отчёт Playwright с DSL и трафиком](../../../var/compatibility/2026-12-04T17-55-58.135Z/coverage-report.json)

### Повтор исходных сценариев и локального `pr`

Повторы использовали тестовый проект с выключенным `PROXY_STREAM_FIELDS`.
Первый `pr` после других сценариев встретил на эталоне существующий
маппинг `logs` без `level: keyword`. На кандидате прошли все три проверки.
[Отчёт запуска с общей фикстурой](../../../var/compatibility/2026-12-04T17-49-22.599Z/coverage-report.json)

На свежем проекте `kvl-stream-regression` команда
`docker compose -p kvl-stream-regression -f docker/docker-compose.compatibility.yml -f docker/docker-compose.compatibility-traffic.yml run -T --no-deps --rm checks pr`
прошла 3 из 3 на обеих сторонах. Проверены `DISC-KQL-STARTER`,
`DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM`.
[Отчёт повторного pr](../../../var/compatibility/2026-12-04T17-53-23.551Z/coverage-report.json)

| Сценарий | Результат | Отчёт |
|---|---|---|
| `DISC-SIDEBAR-INFERRED-MULTI-FIELD` | Обе стороны прошли | [Отчёт](../../../var/compatibility/2026-12-04T17-47-23.312Z/coverage-report.json) |
| `DISC-FILTER-EDITOR-MESSAGES` | Обе стороны прошли | [Отчёт](../../../var/compatibility/2026-12-04T17-47-52.729Z/coverage-report.json) |
| `DISC-SIDEBAR-MULTI-FIELD` | Обе стороны прошли | [Отчёт](../../../var/compatibility/2026-12-04T17-51-51.118Z/coverage-report.json) |
| `CLASSIC-HISTOGRAM` | Обе стороны прошли | [Отчёт](../../../var/compatibility/2026-12-04T17-54-22.023Z/coverage-report.json) |
| `DISC-GRID-LOAD-MORE` | Обе стороны прошли | [Отчёт](../../../var/compatibility/2026-12-04T17-54-48.746Z/coverage-report.json) |
| `DISC-GRID-LOAD-MORE-OLD-NEW` | Обе стороны прошли | [Отчёт](../../../var/compatibility/2026-12-04T17-55-08.932Z/coverage-report.json) |

### Сравнительный замер VictoriaLogs

Команда `stream run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --performance`
сравнила точный обычный фильтр и селектор в одном окне с общим фильтром
фикстуры на 96 стримах по
64 записи. Оба запроса вернули те же 64 ID и `doc_count=64`. Среда замера и
полный набор результатов записаны в [отчёте adapter-specific](../../../var/compatibility/2026-12-04T17-34-32.933Z/stream-fields-performance.json).

| Запрос | BlocksProcessed | RowsProcessed | Передано строк | Время трёх запросов, мс |
|---|---:|---:|---:|---|
| `"app":="KEK"` | 96 | 6 144 | 64 | 2,92 / 1,65 / 1,93 |
| `{app="KEK"}` | 1 | 64 | 64 | 2,85 / 2,14 / 1,90 |

В повторном замере счётчики совпали с первым прогоном. Время составило
1,52 / 1,25 / 1,61 мс для обычного фильтра и 1,38 / 1,25 / 1,22 мс
для селектора. [Повторный замер adapter-specific](../../../var/compatibility/2026-12-04T17-43-56.082Z/stream-fields-performance.json)

## Точные фильтры по виртуальному `.keyword`

Проверки 7 декабря 2026 г. выполнены на рабочем дереве поверх `c3f6c1d`.
REST-профиль `kvl-keyword-rest` использовал VictoriaLogs 1.54.0 с digest
`sha256:ee4e820cac3721f5f5d91641b950c22439593adc4224f9655e5333d5a84c1dfe`.
Образ кандидата `sha256:27f942167d1041670bd8bdb83e13f7c181e57b131d03b1f1da051684533991c7`.
Образ исходной ревизии `sha256:a9f06d397b76fc59560c676b2860321211ced6d7a070c9d9b0ddcc8863e790af`.
[Команды воспроизведения](TESTING.md#exact-filters-on-virtual-keyword-fields)

### Go и REST

До правки `go test ./internal/proxy -run ^TestExactKeywordAliasBackendQuery$ -count=1`
упал на перехваченном запросе `* | copy "component" as "component.keyword" | filter ...`.
После правки `go test ./... -count=1 -cover -race` на Go 1.26.0 прошёл.
`go vet ./cmd/... ./internal/...` также прошёл.
Контрактный тест проверяет точный фильтр по исходному полю. Отдельно
проверены AND, OR и отрицание, ошибка на новые декларации с `ignore_above`
и старый сохранённый маппинг. `GET` возвращает его исходное определение,
а поиск находит длинное значение через `.keyword` без проверки лимита.

`keyword run -T --no-deps --build --rm --entrypoint node checks /tests/keyword-rewrite-rest.mjs`
прошёл для `term`, `terms`, `match` и `match_phrase` на явном и автоматическом
маппингах. Проверены точные ID и totals, длинное значение, физическое
подполе, `_source` и ошибка HTTP 400 на новый `ignore_above`.
Точный фильтр по виртуальному полю не использует `copy`. Агрегация
по этому полю использует `copy` после stream-селектора.
[Отчёт REST и замера](../../../var/compatibility/2026-12-06T22-00-21.205Z/keyword-rewrite-rest.json)

После `keyword restart adapter` прошёл исходный stream REST
`keyword run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --rest`.
Перехват подтвердил сохранение селекторов и группировки, включая
`global`, соседние элементы `_msearch` и нулевые бакеты.
[Отчёт stream REST](../../../var/compatibility/2026-12-06T22-00-33.151Z/stream-fields-rest.json)

### Playwright и локальный `pr`

Команда `checks case DISC-STREAM-FIELDS` с traffic и stream overrides
прошла на Kibana с Elasticsearch и с адаптером. Digest платформы
кандидата `sha256:2fada7862c90a31bfcef19b9b15c9559ebab078c142e01d5bba05596b7fe8fc4`.
[Отчёт про stream-селекторы](../../../var/compatibility/2026-12-06T22-01-02.877Z/coverage-report.json)

На `kvl-keyword-browser` с traffic override и выключенной настройкой
стримов прошли
`checks case DISC-SIDEBAR-MULTI-FIELD` и
`checks case DISC-SIDEBAR-INFERRED-MULTI-FIELD`. **Top values** и **+ / −**
дали ожидаемые числа и ID. Перехват **+ / −** показал точную проверку
исходного поля с отрицанием для **−**, без `copy`. KQL вернул точно
`sage-unicode-long` и `sage-long` одним обычным фильтром без `copy`.
Проверка существования включила все семь ID.
[Явный маппинг](../../../var/compatibility/2026-12-06T22-04-02.339Z/coverage-report.json) · [Автосхема](../../../var/compatibility/2026-12-06T22-03-18.694Z/coverage-report.json)

`checks case DISC-FILTER-EDITOR-MESSAGES` на том же профиле прошёл
на обеих сторонах. [Отчёт](../../../var/compatibility/2026-12-06T22-04-22.185Z/coverage-report.json)

В свежем проекте `kvl-keyword-pr` команда
`docker compose -p kvl-keyword-pr -f docker/docker-compose.compatibility.yml run -T --build --rm checks pr`
прошла 3 из 3 на обеих сторонах. Проверены `DISC-KQL-STARTER`,
`DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM`.
Тестовые проекты удалены через `down -v`.
[Отчёт локального pr](../../../var/compatibility/2026-12-06T22-06-04.752Z/coverage-report.json)

### Замер чтения и времени

Перехваченные запросы повторили в одном окне на 16 384 строках в 64 стримах.
Обе версии вернули 64 одинаковых ID, `total=64` и 42 690 байт ответа.
Таблица показывает значение счётчика во всех пяти замерах после прогрева
и медиану времени. Выигрыш во времени на этой фикстуре сопровождался
дополнительным чтением bloom-фильтра. `BytesReadValues` снизился с 19 897 до
1 434, а чтение bloom-фильтра добавило 33 152 байта.
[Пять замеров и исходные запросы](../../../var/compatibility/2026-12-06T22-00-21.205Z/keyword-rewrite-rest.json)

| Запрос | BytesReadTotal | Время VictoriaLogs, мс | Время клиента, мс |
|---|---:|---:|---:|
| `* \| copy ... \| filter ... \| delete ...` | 32 202 | 0,7585 | 1,97 |
| `"keyword_bench":="exact needle"` | 46 891 | 0,2036 | 1,67 |

## Виртуальные `.keyword` без материализации

Проверки 7 декабря 2026 г. выполнены на рабочем дереве поверх `a963494`.
Образ `kvl-keyword-nocopy-baseline:a963494` собран из архива этой ревизии для
сравнения с кандидатом. Версии стенда — Kibana и Elasticsearch 8.19.25,
VictoriaLogs 1.54.0. [Команды воспроизведения](TESTING.md#virtual-keyword-fields-without-materialization)

### Go

- До правки `go test ./internal/proxy -run TestVirtualKeywordBackendQuery -count=1`
  упал на двух запросах. Top values сгруппировал результат по скопированному
  `component.keyword`, а `EXISTS` проверил наличие после `copy`.
  После правки `go test ./... -race -cover` прошёл в контейнере Go 1.26.11. Повтор с `-count=1` также прошёл.
  [Отчёт Go](../../../var/compatibility/2026-12-07T17-42-51.432Z/go-race-cover.log)
  Проверка вложенных `terms`, `multi_terms` и `composite` подтвердила чтение
  одной исходной колонки для двух имён поля и сохранение ключей и счётчиков.

### REST

- `kvl-nocopy-rest` с traffic и stream overrides.
  `run -T --no-deps --rm --entrypoint node checks /tests/keyword-rewrite-rest.mjs`
  прошёл. Подтверждены порядок ID, `total`, `_source`, `_mapping` и `_field_caps`.
  Проверены wildcard, AND с обоими именами поля, смешанный OR, отрицание,
  отсутствующее поле, явное пустое значение, физическое подполе и смешанные
  маппинги. `terms` и `value_count` с селектором `{app="KEK"}` совпали с
  Elasticsearch. [REST и повторный замер](../../../var/compatibility/2026-12-07T17-42-51.432Z/keyword-rewrite-rest.json)
- В том же проекте `run -T --no-deps --rm --entrypoint node checks /tests/stream-fields-rest.mjs --rest`
  прошёл после документированного `restart adapter`. Без предварительного рестарта
  поиск по новому полю `group.keyword` вернул пустую выборку. После рестарта
  прошли селекторы, агрегации, `_msearch` и курсоры.
  [Первый прогон](../../../var/compatibility/2026-12-07T17-41-53.218Z/stream-fields-rest.json) ·
  [Повторный прогон](../../../var/compatibility/2026-12-07T17-42-56.518Z/stream-fields-rest.json)

- В том же профиле `run -T --no-deps --rm checks rest` прошёл, 17 из 17, включая
  гистограммы, `terms`, подагрегации, метрики, `composite` и пагинацию.
  [Сводка REST](../../../var/compatibility/2026-12-07T17-43-00.260Z/coverage-report.json)

### Playwright

В проекте `kvl-nocopy-browser` с traffic override прошли
`run -T --no-deps --rm checks case DISC-SIDEBAR-INFERRED-MULTI-FIELD`
и `run -T --no-deps --rm checks case DISC-SIDEBAR-MULTI-FIELD`.
Top values запросил `stats by (container.labels.sage_env)` и вернул
`perf-2-env` (2), затем `perf-regress-2-env` (1). На обоих стендах совпали
проценты и порядок ID для **+ / −**, `EXISTS` и поиска
длинных строк. В перехвате запросы Top values и `EXISTS` читают исходное
поле без `copy` и `delete`.
[Автосхема](../../../var/compatibility/2026-12-07T17-44-36.679Z/coverage-report.json) ·
[Явный маппинг](../../../var/compatibility/2026-12-07T17-45-24.042Z/coverage-report.json)

В проекте `kvl-nocopy-stream` с traffic и stream overrides
`run -T --no-deps --rm checks case DISC-STREAM-FIELDS` прошёл на обоих
стендах. Подтверждены ID, порядок, `total` и бакеты гистограммы, в том числе
при AND с основным и виртуальным полем под селектором `{app="KEK"}`.
В первом прогоне редактор отправил только `API`. Первый Enter не подтвердил
`KEK`. Тест теперь ждёт появления каждого выбранного значения.
[Первый прогон](../../../var/compatibility/2026-12-07T17-46-14.794Z/coverage-report.json) ·
[Трасса](../../../var/compatibility/2026-12-07T17-46-14.794Z/DISC-STREAM-FIELDS-candidate.zip) ·
[Повторный прогон](../../../var/compatibility/2026-12-07T17-48-53.039Z/coverage-report.json)

В свежем проекте `kvl-nocopy-editor` с traffic override прошёл
`run -T --no-deps --rm checks case DISC-FILTER-EDITOR-MESSAGES`.
Проверены точные ID и totals для редактора фильтров, включая сохранение
нескольких значений и условие по `details.keyword`. Запуск в проекте
после `pr` остановился на подготовке из-за ранее объявленного маппинга.
[Подготовка после pr](../../../var/compatibility/2026-12-07T17-51-30.223Z/coverage-report.json) ·
[Чистый проект](../../../var/compatibility/2026-12-07T17-53-01.851Z/coverage-report.json)

### Локальный `pr`

В свежем проекте с базовым Compose команда
`docker compose -p kvl-nocopy-pr -f docker/docker-compose.compatibility.yml run -T --build --rm checks pr`
прошла 3 из 3 на обоих стендах. Проверены `DISC-KQL-STARTER`,
`DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM`.
[Отчёт локального pr](../../../var/compatibility/2026-12-07T17-50-22.383Z/coverage-report.json)

Тестовые Compose-проекты удалены через `down -v`.

### Фактический LogsQL

```text
Top values до
* | copy "component" as "component.keyword" | sort by (_time desc, _stream_id, _msg, _id) limit 500 | stats by (component.keyword) count() as count
Top values после
* | sort by (_time desc, _stream_id, _msg, _id) limit 500 | stats by (component) count() as count

EXISTS до
* | copy "component" as "component.keyword" | filter ("component.keyword":* OR _kvl_empty_fields:json_array_contains_any("component.keyword")) | stats count() as count
EXISTS после
("component":* OR _kvl_empty_fields:json_array_contains_any("component")) | stats count() as count

Terms с селектором после
{app="KEK"} | stats by (component) count() as count

Измеренный wildcard до
* | copy "keyword_bench" as "keyword_bench.keyword" | filter "keyword_bench.keyword":~"^(?:exact needl.)$" | delete "keyword_bench.keyword"
Измеренный wildcard после
"keyword_bench":~"^(?:exact needl.)$"

Измеренная агрегация terms до
* | copy "keyword_bench" as "keyword_bench.keyword" | stats by (keyword_bench.keyword) count() as count
Измеренная агрегация terms после
* | stats by (keyword_bench) count() as count
```

### Замер на общей фикстуре

У обеих версий одна фикстура из 16 384 событий в 64 стримах и одно окно.
После прогрева выполнено пять повторов с чередованием порядка версий.
В таблице медианы и разница кандидата относительно базовой ревизии.
Обе версии вернули 64 одинаковых ID и `total=64` для wildcard. Для
`terms` совпали `total=16384`, десять бакетов в порядке ответа,
`doc_count=64` у первого бакета и по 1 у остальных. Нативный повтор
подтвердил совпадение всех 16 321 групп и их счётчиков.
[Запросы и пять замеров](../../../var/compatibility/2026-12-07T17-42-51.432Z/keyword-rewrite-rest.json)

| Запрос | RowsProcessed до → после (Δ) | BytesReadTotal до → после (Δ) | Время VictoriaLogs, мс до → после (Δ) | Время клиента, мс до → после (Δ) |
|---|---:|---:|---:|---:|
| Wildcard | 16 384 → 16 384 (0) | 32 202 → 32 202 (0) | 1,1484 → 1,5138 (+0,3654) | 2,5394 → 2,3434 (−0,1960) |
| Terms | 16 384 → 16 384 (0) | 31 021 → 31 021 (0) | 6,9144 → 7,0535 (+0,1391) | 18,7438 → 17,3543 (−1,3895) |

В первом прогоне wildcard прочитал 6 450 → 32 202 байта (+25 752),
время VictoriaLogs изменилось с 0,5699 до 1,3575 мс (+0,7876 мс).
Для `terms` осталось 31 021 байт, а время изменилось с 9,3819 до
8,2340 мс (−1,1479 мс). В обоих прогонах для каждого запроса обработано
по 16 384 строк. [Первый замер](../../../var/compatibility/2026-12-07T17-40-50.276Z/keyword-rewrite-rest.json)

### Multi-match с виртуальным полем по умолчанию

Проверка 7 декабря 2026 г. выполнена на рабочем дереве поверх `196802e`.
До исправления Go-тест зафиксировал запрос к VictoriaLogs
`("env.keyword":"prod") | stats count() as count` при
`index.query.default_field = env.keyword` и `multi_match` без `fields`.
После исправления запрос стал `("env":="prod") | stats count() as count`.
В живом поиске тот же фильтр пришёл как `("env":="prod")`.

| Настройка | Фактический фильтр | ID в порядке ответа | `total` |
|---|---|---|---:|
| Виртуальное `env.keyword` | `("env":="prod")` | `long` | 1 |
| Виртуальное `env.keyword` и обычное `message` | `("env":="prod" OR "message":"prod")` | `long`, `missing` | 2 |
| Физическое `env.keyword` | `("env.keyword":"prod")` | `longer` | 1 |
| Сброс настройки | `(*:"prod")` | `long`, `longer`, `missing` | 3 |

В фикстуре у `long` исходное `env=prod` и физическое `env.keyword=dev`.
У `longer` исходное `env=prod-eu` и физическое `env.keyword=prod`.
Виртуальный фильтр исключил `prod-eu`. Перехват всех четырёх случаев
подтвердил отсутствие `copy`.
[Отчёт живого REST-прогона](../../../var/compatibility/2026-12-07T18-29-10.339Z/keyword-rewrite-rest.json)

Go-команды выполнились в образе `golang:1.26.11`. Первая ожидаемо упала
до правки на виртуальном и смешанном случаях. После правки обе проверки
пакетов прошли.

```sh
go test ./internal/proxy -run '^TestLogIndexDefaultKeywordBackendQuery$' -count=1
go test ./internal/proxy ./internal/query -count=1
go test ./internal/proxy ./internal/query -race -count=1
```

Расширенный REST-набор прошёл с VictoriaLogs 1.54.0 и Elasticsearch 8.19.25
в отдельном Compose-проекте. После проверки проект удалён.

```sh
export COMPAT_ADAPTER_REVISION=196802e COMPAT_ADAPTER_STATUS=working-tree
default_keyword() {
  docker compose -p kvl-default-keyword-rest \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml \
    -f docker/docker-compose.compatibility-stream-fields.yml "$@"
}
default_keyword build checks adapter
default_keyword up -d elasticsearch adapter
default_keyword run -T --no-deps --rm --entrypoint node checks /tests/keyword-rewrite-rest.mjs --rest-only
default_keyword down -v
```

## Одна выборка Top values в Classic Discover

Проверка 8 декабря 2026 г. сравнила исходную ревизию `8f3c7a4` с
рабочим деревом на VictoriaLogs 1.54.0. В фикстуре 16 384 записи,
`shard_size=5000`, две записи с одинаковым timestamp на границе и
29 записей без поля внутри выборки. Из 13 значений в выборке запрос
возвращает 10. У обоих вариантов совпали весь REST-ответ без `took`,
`sample.doc_count=5000`, `value_count=4971`, порядок и счётчики
бакетов и `sum_other_doc_count=291`.

### Фактические запросы к VictoriaLogs

Исходная проверка ожидаемо завершилась с кодом 1 после проверки ответа.
Перехват зафиксировал два одинаковых отбора по `shard_size`.

```text
fixture:compat-discover-top-values | sort by (_time desc, _stream_id, _msg, _id) limit 5000 | stats count() as count, count(sample_component) as __m0
fixture:compat-discover-top-values | sort by (_time desc, _stream_id, _msg, _id) limit 5000 | stats by (sample_component) count() as count
```

На кандидате перехват зафиксировал один отбор. В обоих случаях запрос
к `sample_component.keyword` использовал исходное поле `sample_component`.

```text
fixture:compat-discover-top-values | sort by (_time desc, _stream_id, _msg, _id) limit 5000 | stats by (sample_component) count() as count, count(sample_component) as __sample_value_count
```

### Замер на общей фикстуре

После одного прогрева выполнено пять парных замеров с чередованием
исходной ревизии и кандидата. Для каждого перехваченного запроса повтор
с `query_stats` дал счётчики VictoriaLogs. В таблице приведены медианы.
Задержка REST измерена со стороны клиента адаптера.

| Метрика | До | После |
|---|---:|---:|
| Обращения к VictoriaLogs | 2 | 1 |
| `RowsProcessed` | 32 768 | 16 384 |
| `BytesReadTotal` | 36 486 | 18 243 |
| Сумма `QueryDurationNsecs`, мс | 27,01 | 12,63 |
| Задержка REST, мс | 30,57 | 16,93 |

На этой фикстуре медиана задержки REST снизилась на 13,64 мс (44,6%).
[Исходная падающая проверка](../../../var/compatibility/2026-12-07T18-49-52.934Z/discover-top-values-rest.json) ·
[Сравнительный отчёт](../../../var/compatibility/2026-12-08T07-52-15.578Z/discover-top-values-rest.json)

### Команды REST и Go

Go-команды выполнились в образе `golang:1.26.11`. Первая до исправления
ожидаемо обнаружила лишний запрос. После исправления прошёл весь набор
с детектором гонок и покрытием.

```sh
go test ./internal/query -run '^TestBuildAggPlan_FieldStatsSampler$' -count=1
go test ./... -race -cover
go vet ./...
```

Воспроизведение REST из корня репозитория.

```sh
mkdir -p var/top-values-baseline/source
git archive --format=tar --output=var/top-values-baseline/source.tar 8f3c7a4
tar -xf var/top-values-baseline/source.tar -C var/top-values-baseline/source
export COMPAT_BASELINE_IMAGE=kvl-top-values-baseline:8f3c7a4
export COMPAT_BASELINE_REVISION=8f3c7a4 COMPAT_ADAPTER_REVISION=8f3c7a4
docker build -t "$COMPAT_BASELINE_IMAGE" var/top-values-baseline/source
top_values() {
  docker compose -p kvl-top-values \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml "$@"
}
top_values build checks
top_values up -d adapter-baseline
top_values run -T --no-deps --rm --entrypoint node checks /tests/discover-top-values-rest.mjs --baseline-only
top_values up -d --build adapter
top_values run -T --no-deps --rm --entrypoint node checks /tests/discover-top-values-rest.mjs
```

### Playwright в Classic Discover

На Kibana/Elasticsearch 8.19.25 и на кандидате Kibana 8.19.25 с
VictoriaLogs 1.54.0 оба сценария для `.keyword` подтвердили порядок
`perf-2-env`, `perf-regress-2-env`, проценты 66,7% и 33,3% и точные
результаты после **+ / −**. Перехват кандидата подтвердил один отбор
на открытие **Top values** и обращение к исходному полю.

- [DISC-SIDEBAR-INFERRED-MULTI-FIELD](../../../var/compatibility/2026-12-08T07-53-02.899Z/coverage-report.json)
- [DISC-SIDEBAR-MULTI-FIELD](../../../var/compatibility/2026-12-08T07-54-52.660Z/coverage-report.json)

```sh
top_values stop adapter-baseline
top_values up -d kibana-reference kibana-candidate
top_values run -T --no-deps --rm checks case DISC-SIDEBAR-INFERRED-MULTI-FIELD
top_values run -T --no-deps --rm checks case DISC-SIDEBAR-MULTI-FIELD
top_values down -v
```

Сценарий `DISC-STREAM-FIELDS` прошёл на обоих стендах. Для `app`
отобразились `KEK`, `API`, `KEK-worker`, `kek` в этом порядке,
с 82,4%, 5,9%, 5,9% и 5,9%. После `app: (KEK OR API)` остались
`KEK` (93,3%) и `API` (6,7%). Проверки **+ / −** также прошли.
В трафике под активным фильтром виден один запрос.
[DISC-STREAM-FIELDS](../../../var/compatibility/2026-12-08T07-55-50.115Z/coverage-report.json)

```text
{app in ("KEK","API")} | sort by (_time desc, _stream_id, _msg, _id) limit 5000 | stats by (app) count() as count, count(app) as __sample_value_count
```

```sh
top_values_stream() {
  docker compose -p kvl-top-values-stream \
    -f docker/docker-compose.compatibility.yml \
    -f docker/docker-compose.compatibility-traffic.yml \
    -f docker/docker-compose.compatibility-stream-fields.yml "$@"
}
top_values_stream build checks adapter
top_values_stream up -d kibana-reference kibana-candidate
top_values_stream run -T --no-deps --rm checks case DISC-STREAM-FIELDS
top_values_stream down -v
```

### Локальный `pr`

В свежем проекте с базовым профилем прошли `DISC-KQL-STARTER`,
`DISC-GRID-SIZE-OPTIONS` и `A3-AGG-CUMULATIVE-SUM` на обоих стендах.
[Отчёт `pr`](../../../var/compatibility/2026-12-08T07-58-04.065Z/coverage-report.json)

```sh
docker compose -p kvl-top-values-pr -f docker/docker-compose.compatibility.yml run -T --build --rm checks pr
docker compose -p kvl-top-values-pr -f docker/docker-compose.compatibility.yml down -v
```

## Открытые проверки

Два запуска `inventory` на закреплённых архивах дали побайтно одинаковые каталог, сводку и отчёт доказательств. Сводка содержит 186 591 запись, включая записи файлов и регистрации. Код выхода `1` отражает 28 878 открытых записей, из них 27 294 требуют классификации утверждений, 1 559 относятся к неразрешённым файлам, 25 — к файлам выбранных форматов без распознанных именованных кейсов. Эти числа описывают работу по инвентаризации.

| Область спеки | Осталось подтвердить |
|---|---|
| P0 Kibana | Клик из `P0-DISC-SEARCH` покрыт в `CLASSIC-HISTOGRAM`. Архивный FTR Discover остаётся выборочным, предыдущий запуск остановился при инициализации ChromeDriver. Основные проверки `P0-DASH-DISC`, `P0-DASH-FILTER` и `P0-DASH-TIME` исполнены через Playwright. История Dashboard, автообновление из URL и `dateFormat` остаются выборочными, перенос закреплённого фильтра зависит от профиля. |
| P1 | Проверки Data Grid и выбранные проверки ES&#124;QL исполнены. Для Dashboard проверены клонирование и отвязка сохранённого поиска, редактирование Lens by value в treemap и pie и собственный период Lens в обеих ветках. Дочерние агрегации для части date histograms остаются [ограничены](../../API.md#aggregation-coverage). Сохранение Lens в библиотеку и прямое открытие редактора отложены до применимого профиля редактирования. Миграции старых панелей относятся к профилю обновления. |
| Classic K1–K6 | Все 72 различных выражения из 21 именованного REST-кейса проверены через Classic. Добавлены отдельные проверки формы DSL, масок и экранирования, dotted-полей, null и пустых строк, смешанного mapping и синтаксических ошибок. REST `query.kql` по-прежнему проверяется отдельно на эталоне. Расхождения адаптера приведены выше. |
| Classic T1, S1, PG1–PG2 | T1 покрывает абсолютные и относительные окна, пересечения с KQL и клик по гистограмме. S1 покрывает сортировку в обоих направлениях, tie-break, точные REST-ключи и отображение смешанных timestamp. PG1–PG2 проверены от обычных offset и точных date-курсоров до серверного Load more. Расхождения адаптера приведены выше. |
| Производительность сортированного Discover | § 3.3 реализован для сортировки `@timestamp` + `_doc` в обоих направлениях. REST-запросы с ненулевым смещением `from`, `collapse` или другими сортировками используют базовый путь, который читает все совпадения. [Требования и тесты](KIBANA-8.19.25-TEST-SPEC.md#33-оптимизация-сортированной-выдачи-discover) |
| Classic A1–A3 | Исполнены REST-проверки гистограмм, terms, метрик, подагрегаций, pipeline и composite. Легенда и фильтр Discover проверены отдельно через Playwright. Расхождения адаптера приведены выше. |
| Профили и устойчивость | Восстановление после рестарта с тем же томом проверено на обоих стендах. Миграционные обработчики адаптера проверены по коду. Сквозное обновление между версиями и Lucene отложены до соответствующих профилей. Для конфигураций с `PROXY_TENANTS` доступен локальный прогон `multi-tenant`. |
| Приёмка текущего профиля | Короткий `pr`-прогон проверен локально. Разовая проверка чувствительности по ID и `doc_count` выполнена. |
| Инвентаризация и полный прогон | Локальный `inventory` строит каталог с обоих закреплённых исходников. Все десять контрольных находок обнаружены, шесть регистраций Elasticsearch сопоставлены с отчётами Gradle. Для трёх REST-кейсов привязаны отдельные утверждения. **Отложено:** классификация и привязка остальных применимых утверждений, сверка с раннерами Kibana, раскрытие динамических, наследуемых и Gradle-регистраций и реализация `full`. Подтверждённые дефекты можно исправлять отдельными задачами. |
