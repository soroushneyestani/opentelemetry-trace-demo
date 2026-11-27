# SQLite workload and tracing

The pure-Go SQLite driver executes queries in the same process. At startup one connection initializes an in-memory table with synthetic data. The item lookup uses a parameterized ID and a fixed projection. The normal row returns score 7. The overflow fixture contains the smallest signed 64-bit integer, whose absolute value lies outside SQLite's signed integer range. The resulting SQL error supplies a deterministic failure without altering the database.

`/scenarios/slow` uses a fixed bound of 120,000 terms in a recursive CTE and returns the sum 7,200,060,000. This workload makes actual SQL time visible in the child span. It avoids sleeps and depends on a fixed work limit. Each SQL call receives a derived request context carrying cancellation and its database deadline.

The manual database client spans cover the SQL call through result scanning. A lookup failure due to a missing row is an expected result. Spans omit statements, parameter values and credentials. Timing includes acquisition of the single connection as well as observed execution and decoding. The benchmark uses the same normal lookup in every mode. [Database span conventions](https://opentelemetry.io/docs/specs/semconv/db/database-spans/)
