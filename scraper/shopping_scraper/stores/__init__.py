from .auchan import Auchan
from .base import Blocked, ParseError, ProductGone, Store
from .continente import Continente
from .lidl import Lidl
from .pingodoce import PingoDoce

STORES: dict[str, Store] = {s.id: s for s in (Continente(), PingoDoce(), Auchan(), Lidl())}


def store_for_url(url: str) -> Store | None:
    for store in STORES.values():
        if store.product_url_re.search(url):
            return store
    return None


__all__ = ["STORES", "Blocked", "ParseError", "ProductGone", "Store", "store_for_url"]
