# Анализ нагрузки в Kubernetes

Сервис принимает измерения CPU и RPS, прогнозирует следующую точку и отмечает отклонения более чем на два стандартных отклонения. Все поды используют одно окно Redis. Нагрузочный генератор, кластер и мониторинг работают локально.

[Отчёт](docs/report.pdf) · [Презентация](docs/presentation.pdf) · [Формат API и методика проверки](docs/api.md) · [Протоколы и скриншоты](evidence/)

## Что показал локальный тест

| Профиль Locust | Время, с | Успешные POST | Запросы/с | p95, мс | p99, мс | Ошибки |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| [500 RPS](evidence/load-500.log) | 309,894 | 154 937 | 499,97 | 2 | 8 | 0 |
| [1 100 RPS](evidence/load-1100.log) | 94,887 | 104 355 | 1 099,78 | 1 | 10 | 0 |

- В обоих прогонах p99 оказался ниже 50 мс. Отдельные ответы заняли до 656 мс. Скорость рассчитана по монотонным часам. Итоговые счётчики и перцентили взяты из логов Locust. Файлы `*_stats.csv` отражают последний периодический замер до остановки.
- [Готовых реплик](evidence/scaling.log) стало три через 50 секунд и четыре через 230 секунд. Пятую [HPA запросил](evidence/hpa-events.log) через три секунды после окончания нагрузки. Журнал включает период прогрева, когда metrics-server ещё не получил показатели CPU.
- [Все 400 проверок GET](evidence/availability.csv) вернули корректный результат. Пробы раз в секунду не исключают более коротких перерывов.
- [При чтении одного окна](evidence/cache.log) кэш сократил среднюю задержку на 45,30% внутри обработчика и на 18,30% через Ingress. Цель в 20% достигнута внутри сервиса. На время сравнения запись остановлена.
- На [5 000 синтетических событиях](evidence/tests.log) точность по формуле 100% минус MAPE составила 96,22% для CPU и 96,25% для RPS. Найдены все 50 размеченных всплесков. Доля ложных срабатываний среди обычных событий равна 8,24%.

## Как проходит запрос

```mermaid
flowchart LR
  L[Locust] -->|POST /analyze| I[NGINX Ingress]
  I --> S[Service analyzer]
  S --> G[Go · 2–5 реплик]
  H[HPA · CPU 70%] -->|масштабирует| G
  G <-->|окно и кэш| R[(Redis)]
  P[Prometheus] -->|GET /metrics каждые 5 с| G
  F[Grafana] -->|PromQL| P
  P -->|AnomalyBurst| A[Alertmanager]
```

Клиент передаёт одно измерение за запрос. Lua-скрипт атомарно добавляет его, оставляет последние 51 запись, сбрасывает кэш и возвращает снимок списка. Обработчик через канал передаёт снимок горутине. Она вычисляет среднее и стандартное отклонение по предыдущим 50 записям. Задержку и ответы учитывает каждая реплика, Prometheus собирает их по адресам готовых подов.

## Локальный запуск

Для повторения нужен Linux с Docker, например VM Colima, а также Minikube, kubectl, Helm 3.18 и Python 3. Все команды ниже выполняются внутри одной такой машины из корня проекта. На Mac с Colima скопируйте репозиторий внутрь VM или используйте смонтированный каталог. Понадобится сеть для загрузки зависимостей, чартов и образов. Нагрузку направляйте на локальный адрес Minikube.

В новой среде создайте профиль. Для готового профиля проверьте наличие дополнений. Имя можно изменить через `PROFILE`. Скрипт использует выделенный namespace `highload`.

```bash
export PROFILE=final-project
minikube start -p "$PROFILE" --driver=docker --container-runtime=containerd --nodes=2 --cpus=4 --memory=4096
minikube -p "$PROFILE" addons enable ingress
minikube -p "$PROFILE" addons enable metrics-server
minikube -p "$PROFILE" addons enable dashboard
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo add grafana https://grafana.github.io/helm-charts
helm repo update
bash deploy/install.sh
```

Если чарты уже скачаны, можно указать `CHART_DIR` с файлами `redis-28.3.20.tgz`, `prometheus-31.0.2.tgz` и `grafana-8.15.0.tgz`. Переменная `MONITOR_NODE` позволяет закрепить Prometheus и Grafana на узле с готовыми образами. [Повторная установка](evidence/redeploy.log) проверена с локальными чартами и `MONITOR_NODE=final-project`. При первом запуске дождитесь готовности NGINX и назначения адреса в `kubectl --context "$PROFILE" -n highload get ingress`.

Сценарий собирает Go в Docker, загружает образ в Minikube и устанавливает Redis, Prometheus с Alertmanager и Grafana. Для обнаружения подов выданы права чтения в одном namespace. Настройки Redis рассчитаны на учебные данные. При перезапуске Redis окно нужно наполнить заново. Политика `volatile-lru` при давлении на память вытесняет записи с TTL, включая кэш, и сохраняет список событий без TTL. Порог памяти Redis составляет 128 МиБ.

```bash
ip=$(minikube -p "$PROFILE" ip)
curl -fsS -H 'Host: pulse.test' -H 'Content-Type: application/json' \
  -d '{"timestamp":1797884100000,"cpu":36.4,"rps":790}' "http://$ip/analyze"
curl -fsS -H 'Host: pulse.test' "http://$ip/metrics" | grep '^analyze_'
```

Для тестов кода на машине с Go 1.24+ выполните `go test -race -v -count=1 ./...` и `go vet ./...`. Тесты запускают miniredis в памяти. Для нагрузочных замеров нужен настоящий Redis в Kubernetes.

## Нагрузка и измерения

В отдельном терминале наблюдайте `kubectl --context "$PROFILE" -n highload get hpa -w`. Первый расчёт CPU может занять больше минуты. HPA добавляет до двух подов за минуту, диапазон 2–5. Запрос CPU на реплику равен 80m, лимит равен одному ядру.

```bash
bash load/run.sh 500 310
bash load/run.sh 1100 95
python3 load/cache.py "$ip"
```

Один процесс Locust распределяет запуски между 25 клиентами по монотонным часам. При отставании генератор догоняет расписание. Клиент проверяет HTTP 200 и совпадение полей отправленного события с ответом. На каждое сотое событие приходится всплеск. Первый прогон длится 310 секунд для запаса при старте. Сценарий обновляет файлы своего профиля в `evidence/`.

Для сравнения кэша остановите запись после заполнения окна. Первый тест чередует пары GET через Ingress. Второй измеряет непосредственно обработчик на одной реплике по разнице суммы и числа наблюдений гистограммы. Запустите проброс и тест в разных терминалах. Во время второго теста исключите другие GET к /analyze.

```bash
kubectl --context "$PROFILE" -n highload port-forward deploy/analyzer 18089:8080
python3 load/cache.py 127.0.0.1:18089 --single-pod | tee -a evidence/cache.log
```

## Мониторинг и профилирование

Выполните каждый проброс в отдельном терминале с тем же профилем. Для доступа к Grafana достаточно роли Viewer в локальной сети. Получатель Alertmanager `local` оставляет оповещения в стенде.

```bash
kubectl --context "$PROFILE" -n highload port-forward svc/board-grafana 13001:80
kubectl --context "$PROFILE" -n highload port-forward svc/pulse-prometheus-server 19090:80
kubectl --context "$PROFILE" -n highload port-forward svc/pulse-alertmanager 19093:9093
kubectl --context "$PROFILE" -n highload port-forward deploy/analyzer 16061:6060
```

- [Нагрузка и задержка](http://127.0.0.1:13001/d/traffic/view) показывает сумму скоростей успешных POST, p95 в обработчике, число доступных целей и распределение по подам.
- [Аномалии и кэш](http://127.0.0.1:13001/d/signals/view) показывает прирост за минуту, долю и частоту аномалий, попадания и промахи кэша.
- [Правила Prometheus](http://127.0.0.1:19090/rules) и [Alertmanager](http://127.0.0.1:19093/) показывают состояние AnomalyBurst. Порог — более пяти аномалий за минуту по всем подам.

Чтобы повторить обе фазы нагрузки, запустите `bash load/suite.sh`. Этот вариант также делает прогрев, записывает состояние HPA и Deployment раз в десять секунд, проверяет GET раз в секунду и сравнивает время чтения через Ingress. Отдельно выполните сравнение на одном поде, как описано выше. Снимайте профиль во время нагрузки. Выгружайте метрики после завершения теста и ещё двух циклов сбора.

```bash
go tool pprof -top -nodecount=12 'http://127.0.0.1:16061/debug/pprof/profile?seconds=30'
python3 load/summary.py | tee evidence/summary.log
python3 load/observations.py "$(cat evidence/start.txt)" "$(cat evidence/stop1100.txt)" > evidence/prometheus.csv
```

В [журнале масштабирования](evidence/scaling.log) после метки UTC идут строки `kubectl get hpa` и `kubectl get deploy`. Поле READY второй строки отражает готовые и желаемые реплики. Метрики CPU запаздывают, а `up` в Grafana отражает успешный опрос, поэтому отметки переходов могут различаться.

## Условия измерения

- Использовался существующий двухузловой Minikube 1.39.0 с Kubernetes 1.37.0. VM Colima получила 8 CPU и 18 ГиБ. Стенд делил ресурсы с другими локальными приложениями. Для Grafana и Prometheus в этой VM дополнительно указал `nodeSelector` на узел final-project с уже загруженными образами. Для Prometheus выбрал RollingUpdate при переносе на этот узел.
- Пустые поля и NaN в начале [выгрузки Prometheus](evidence/prometheus.csv) означают, что ещё недостаточно данных для соответствующего запроса. Для расчёта rate нужны как минимум две точки.
- На момент испытания образ Bitnami Redis содержал версию 8.10.5, digest `sha256:94663aefa4f26531c1f63dfe3d0ea175c45a6b70cd3d30323324a86d928532b0`. Для предварительной загрузки использовал `minikube -p "$PROFILE" image load bitnami/redis:latest --daemon`. Тег latest у поставщика может измениться.
- Основная оценка пропускной способности берётся из строки Monotonic duration каждого лога. Системное время VM корректируется во время эксперимента. Колонка Requests/s в CSV Locust опирается на эти часы. Количество запросов и задержки приведены в исходном виде.
- [Снимки](evidence/screens/) включают страницы Grafana, Kubernetes Dashboard и открытые в браузере локальные журналы команд. Команды для проверки API используют IP текущего Minikube. Для другого профиля подставьте его IP.
