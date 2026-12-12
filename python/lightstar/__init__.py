"""LightStar automation API client.

    from lightstar import LightStar, LightStarError

    ls = LightStar("https://127.0.0.1:10010", token="lst_...")
    print(ls.health()["status"])
"""

from .client import LightStar
from .errors import LightStarError, LightStarTimeout

__all__ = ["LightStar", "LightStarError", "LightStarTimeout"]
__version__ = "2.0.2"
