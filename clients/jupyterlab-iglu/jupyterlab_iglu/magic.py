"""%iglu in a notebook: the igloo's status and its data sources (spec §12.20)."""

from datetime import datetime, timezone

from . import agent


def describe(info: dict | None, now: datetime | None = None) -> str:
    """What %iglu prints."""
    if info is None:
        return "Iglu has not told this igloo about itself yet."
    now = now or datetime.now(timezone.utc)
    lines = [f"{info['name']}: {info['template']} {info['template_version']}, {info['cores']} cores, "
             f"{round(info['memory_mb'] / 1024)} GB memory, {info['disk_gb']} GB disk"]
    if info.get("status"):
        lines.append(f"State: {'under review' if info['status'] == 'quarantined' else info['status']}.")
    if info.get("idle_stop_at"):
        stop = datetime.fromisoformat(info["idle_stop_at"].replace("Z", "+00:00"))
        mins = max(0, -(-int((stop - now).total_seconds()) // 60))
        lines.append(f"Idle stop in {mins} min.")
    sources = info.get("sources") or []
    if not sources:
        lines.append("No data sources are attached.")
    else:
        lines.append("Data sources:")
        lines += [f"  {s['name']} ({s['environment']}, {s['mode']}, {s['status']}): {', '.join(s['env_vars']) or 'no variables'}"
                  for s in sources]
    return "\n".join(lines)


def iglu(line: str = ""):
    """%iglu shows the igloo; %iglu sources lists only the data sources; %iglu done <step> ticks a tutorial step."""
    words = line.split()
    if len(words) == 2 and words[0] == "done":
        try:
            agent.tutorial_step(words[1])
        except OSError as e:
            print(f"Iglu could not be told this time ({e}). Run the cell again later.")
            return
        print("Done: Iglu's learning centre shows this step.")
        return
    try:
        info = agent.igloo()
    except OSError:
        print("The igloo's agent cannot be reached.")
        return
    if line.strip() == "sources" and info is not None:
        for s in info.get("sources") or []:
            print(s["name"])
        return
    print(describe(info))
