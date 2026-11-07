"""Builds an independent batch reference for P4.6 from a saved Feed Satelit stream.

It shares no code with fire-processor. It first applies every detection, update, and
retract of the whole stream, then forms fires from the final detections with the
Definisi Kebakaran: confidence l is left out, two detections are linked when they are
at most 1.0 km and 360 minutes apart, links chain, and a set of at least two is a fire.
There is no lateness limit and arrival order does not matter, so differences against
fire-processor show what event-time processing with a watermark changes.

    python services/fire-processor/scripts/fire_reference.py feed.sse reference.json
"""
import json
import math
import sys
from collections import defaultdict

EARTH_RADIUS_KM = 6371.0088
LINK_KM = 1.0
LINK_MINUTES = 360
CELL = 0.01


def events(path):
    kind, data = None, None
    for line in open(path, encoding="utf-8"):
        line = line.rstrip("\n")
        if line.startswith("event: "):
            kind = line[7:]
        elif line.startswith("data: "):
            data = line[6:]
        elif not line and kind:
            yield kind, data
            kind, data = None, None


def raw_tokens(data):
    """Returns the detection with numbers kept as the feed's own text, as in the key."""
    return json.loads(data, parse_float=str, parse_int=str)["detection"]


def minute_of(date, hhmm):
    from datetime import datetime, timezone
    day = datetime.strptime(date, "%Y-%m-%d").replace(tzinfo=timezone.utc)
    clock = int(hhmm)
    return int(day.timestamp()) // 60 + clock // 100 * 60 + clock % 100


def final_detections(path):
    detections = {}
    for kind, data in events(path):
        if kind == "detection":
            d = raw_tokens(data)
            key = "|".join([d["satellite"], d["acq_date"], d["acq_time"], d["latitude"], d["longitude"]])
            if key not in detections:
                detections[key] = {"key": key, "satellite": d["satellite"], "minute": minute_of(d["acq_date"], d["acq_time"]),
                                   "lat": float(d["latitude"]), "lon": float(d["longitude"]),
                                   "confidence": d["confidence"], "frp": float(d["frp"]), "retracted": False}
        elif kind == "update":
            body = json.loads(data)
            target = detections.get(body["key"])
            if target and not target["retracted"]:
                changes = body.get("changes", {})
                target["frp"] = float(changes.get("frp", target["frp"]))
                target["confidence"] = changes.get("confidence", target["confidence"])
        elif kind == "retract":
            target = detections.get(json.loads(data)["key"])
            if target:
                target["retracted"] = True
    return [d for d in detections.values() if d["confidence"] != "l" and not d["retracted"]]


def distance_km(a, b):
    phi1, phi2 = math.radians(a["lat"]), math.radians(b["lat"])
    d_phi, d_lambda = math.radians(b["lat"] - a["lat"]), math.radians(b["lon"] - a["lon"])
    h = math.sin(d_phi / 2) ** 2 + math.cos(phi1) * math.cos(phi2) * math.sin(d_lambda / 2) ** 2
    return 2 * EARTH_RADIUS_KM * math.asin(min(1, math.sqrt(h)))


def components(points):
    parent = list(range(len(points)))

    def find(i):
        while parent[i] != i:
            parent[i] = parent[parent[i]]
            i = parent[i]
        return i

    grid = defaultdict(list)
    for i, p in enumerate(points):
        grid[(math.floor(p["lat"] / CELL), math.floor(p["lon"] / CELL))].append(i)
    for (row, col), members in grid.items():
        columns = math.ceil(LINK_KM / (111.195 * CELL * math.cos(math.radians(min(abs(row * CELL) + CELL, 89)))))
        for dr in (-1, 0, 1):
            for dc in range(-columns, columns + 1):
                for j in grid.get((row + dr, col + dc), ()):
                    for i in members:
                        if i < j and abs(points[i]["minute"] - points[j]["minute"]) <= LINK_MINUTES \
                                and distance_km(points[i], points[j]) <= LINK_KM:
                            parent[find(i)] = find(j)
    groups = defaultdict(list)
    for i in range(len(points)):
        groups[find(i)].append(points[i])
    return list(groups.values())


def main():
    points = final_detections(sys.argv[1])
    fires = [g for g in components(points) if len(g) >= 2]
    items = [{"detection_keys": sorted(p["key"] for p in g), "detection_count": len(g),
              "total_frp_mw": round(sum(p["frp"] for p in g), 2)} for g in fires]
    with open(sys.argv[2], "w", encoding="utf-8") as out:
        json.dump({"items": items}, out)
    print(f"included detections {len(points)}, fires {len(fires)}")


if __name__ == "__main__":
    main()
