# actilo-sdk

Python client for the [Actilo](https://github.com/HosniBelfeki/actilo) engine. Standard library only. Python 3.10+.

```bash
pip install actilo-sdk
```

```python
from actilo_sdk import Actilo

actilo = Actilo("http://127.0.0.1:8080", token="")  # token only if ACTILO_API_TOKEN is set

actilo.set_preferences(mode="dry-run")
final = actilo.run_and_wait(
    "archive last week's invoices",
    on_confirm=lambda ev: False,  # every approval is denied unless you return True
)
print(final.get("message"))

for event in actilo.events():       # Server-Sent Events from /api/events
    print(event["type"], event.get("command") or event.get("message"))
```

Methods: `health`, `status`, `readiness`, `modes`, `routines`, `instant`, `run`, `steer`, `stop`, `reset`, `confirm`, `run_routine`, `set_preferences`, `events`, `run_and_wait`. HTTP and connection errors raise `ActiloError`.

## Develop

```bash
python -m unittest discover -s tests -v
```
