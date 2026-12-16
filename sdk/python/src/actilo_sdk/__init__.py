"""Python client for the Actilo engine (REST + Server-Sent Events).

Standard library only. Example::

    from actilo_sdk import Actilo

    dive = Actilo("http://127.0.0.1:8080")
    dive.set_preferences(mode="dry-run")
    result = dive.run_and_wait("open the quarterly report")
    print(result["message"])
"""

from .client import Actilo, ActiloError, MODES, SPEEDS, PROTOCOL_VERSION

__all__ = ["Actilo", "ActiloError", "MODES", "SPEEDS", "PROTOCOL_VERSION"]
__version__ = "0.1.0"
