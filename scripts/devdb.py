#!/usr/bin/env python3
"""سرور PostgreSQL موقت برای توسعه و تست.

این اسکریپت فقط برای محیط توسعه است: یک نمونه PostgreSQL محلی روی سوکت یونیکس
بالا می‌آورد و رشته اتصال را چاپ می‌کند. در production از PostgreSQL واقعی
روی VPS استفاده می‌شود.

اجرا:  python3 scripts/devdb.py [data-dir]
"""
import os
import sys
import time

try:
    import pgserver
except ImportError:
    sys.exit("pgserver نصب نیست: pip install --break-system-packages pgserver")

data_dir = sys.argv[1] if len(sys.argv) > 1 else "/tmp/omegaform-pgdata"
os.makedirs(data_dir, exist_ok=True)

srv = pgserver.get_server(data_dir)
uri = srv.get_uri()

# تبدیل URI به قالب DSN قابل استفاده برای lib/pq
sock = None
for part in uri.split("?", 1)[1].split("&"):
    if part.startswith("host="):
        sock = part.split("=", 1)[1]

dsn = f"postgres://postgres@/postgres?host={sock}&sslmode=disable"
print("DATABASE_URL=" + dsn, flush=True)
print("READY", flush=True)

try:
    while True:
        time.sleep(3600)
except KeyboardInterrupt:
    pass
