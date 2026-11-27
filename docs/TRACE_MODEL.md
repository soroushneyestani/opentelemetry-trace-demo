# Trace model

```text
GET /items/{id}           SERVER
└── item.lookup          INTERNAL
    └── SELECT items     CLIENT (SQLite)

GET /scenarios/slow       SERVER
└── scenario.aggregate   INTERNAL
    └── SELECT aggregate CLIENT (SQLite)
```

All three spans share a trace ID. Each span has its own span ID. The operation's parent is the server span and the SQL client's parent is the operation. A valid external traceparent can provide the server span's parent. Its upstream span may be absent from Jaeger because this demonstration exports only its own spans.

HTTP span names use route templates. Request method, route and response status use stable HTTP semantic conventions. The SQLite spans use `db.system.name`, `db.operation.name`, and, for the item lookup, `db.collection.name`. The span's timestamps capture elapsed time through the actual SQL call. The service name, version and environment are resource attributes.

Successful spans and expected 404 misses keep status unset. Integer overflow on the fixture propagates an operational error through the SQLite, operation and server spans. The SQL span records a sanitized exception event and a short classification. [Error handling](ERROR_HANDLING.md) · [Database conventions](https://opentelemetry.io/docs/specs/semconv/db/database-spans/)
