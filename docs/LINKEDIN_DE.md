Wie viel Zeit eines langsamen HTTP-Requests entfällt tatsächlich auf die Datenbank? Genau das lässt sich mit OpenTelemetry Trace Demo nachvollziehen.

Der kleine Go-Dienst führt echte SQLite-Abfragen aus. In Jaeger kann ich einen erfolgreichen Zugriff, einen reproduzierbaren SQL-Fehler und eine begrenzte rekursive Abfrage vergleichen. Der Trace zeigt den HTTP-Span, die Anwendungsoperation und den Datenbank-Span mit ihren jeweiligen Laufzeiten. Strukturierte Logs verbinden die Request-ID mit der Trace-ID.

Ein reproduzierbarer Benchmark vergleicht dieselbe Last mit einem No-op-Provider und einer aktiven OTLP-Pipeline über den Collector bis Jaeger. Die Messungen gelten für die getestete Umgebung und den synthetischen Workload. Die Dokumentation beschreibt Aufbau, Prüfschritte und Grenzen.

#OpenTelemetry #GoLang #Jaeger #Observability
