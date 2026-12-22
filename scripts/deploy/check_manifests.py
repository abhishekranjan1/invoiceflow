"""Policy checks over the manifests built from the Kustomize overlays.

Usage: python3 -I check_manifests.py <source-dir> <built.yaml> [<built.yaml> ...]

<source-dir> is deploy/k8s (scanned for Secret objects with data). Each built file is the output of
`kustomize build` for one overlay. Exit 0 when every check passes, 1 otherwise; every problem is printed.
"""
import os
import re
import sys

import yaml

FAILS = []


def fail(where, msg):
    FAILS.append(f"{where}: {msg}")


def docs(path):
    with open(path) as f:
        return [d for d in yaml.safe_load_all(f) if isinstance(d, dict)]


def pod_spec(obj):
    kind = obj.get("kind")
    if kind in ("Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job"):
        return obj["spec"]["template"]["spec"], kind
    if kind == "CronJob":
        return obj["spec"]["jobTemplate"]["spec"]["template"]["spec"], kind
    if kind == "Pod":
        return obj["spec"], kind
    return None, kind


def check_container(where, c, pod_sc, long_running):
    name = c.get("name", "?")
    w = f"{where} container {name}"
    res = c.get("resources") or {}
    for part in ("requests", "limits"):
        for r in ("cpu", "memory"):
            if r not in (res.get(part) or {}):
                fail(w, f"resources.{part}.{r} missing")
    if long_running:
        for p in ("readinessProbe", "livenessProbe"):
            if not c.get(p):
                fail(w, f"{p} missing")
    sc = c.get("securityContext") or {}
    if not (sc.get("runAsNonRoot") or pod_sc.get("runAsNonRoot")):
        fail(w, "runAsNonRoot is not true")
    if sc.get("readOnlyRootFilesystem") is not True:
        fail(w, "readOnlyRootFilesystem is not true")
    if sc.get("allowPrivilegeEscalation") is not False:
        fail(w, "allowPrivilegeEscalation is not false")
    drops = ((sc.get("capabilities") or {}).get("drop")) or []
    if "ALL" not in drops:
        fail(w, "capabilities.drop does not include ALL")
    if sc.get("privileged"):
        fail(w, "privileged")
    seccomp = (sc.get("seccompProfile") or pod_sc.get("seccompProfile") or {}).get("type")
    if seccomp not in ("RuntimeDefault", "Localhost"):
        fail(w, "seccompProfile is not RuntimeDefault")
    image = c.get("image", "")
    if "@sha256:" in image:
        pass
    else:
        last = image.rsplit("/", 1)[-1]
        tag = last.split(":", 1)[1] if ":" in last else ""
        if tag in ("", "latest"):
            fail(w, f"image {image!r} has no pinned tag or digest (or uses latest)")
    if image.endswith(":latest") or ":latest@" in image:
        fail(w, f"image {image!r} uses latest")


def matches(selector, labels):
    """Does a LabelSelector (matchLabels, matchExpressions) select this label set?"""
    if selector is None:
        return False
    for k, v in (selector.get("matchLabels") or {}).items():
        if labels.get(k) != v:
            return False
    for e in selector.get("matchExpressions") or []:
        key, op, vals = e["key"], e["operator"], e.get("values") or []
        have = labels.get(key)
        if op == "In" and have not in vals:
            return False
        if op == "NotIn" and have in vals:
            return False
        if op == "Exists" and key not in labels:
            return False
        if op == "DoesNotExist" and key in labels:
            return False
    return True


def lab(name):
    return {"app.kubernetes.io/name": name}


def check_netpol(where, objs):
    pols = [o for o in objs if o.get("kind") == "NetworkPolicy"]
    if not any(
        (p["spec"].get("podSelector") in ({}, None))
        and set(p["spec"].get("policyTypes") or []) >= {"Ingress", "Egress"}
        and not p["spec"].get("ingress")
        and not p["spec"].get("egress")
        for p in pols
    ):
        fail(where, "no default-deny NetworkPolicy (empty podSelector, Ingress+Egress, no rules)")
    egress_edge = ingress_edge = False
    for p in pols:
        n = p["metadata"]["name"]
        spec = p["spec"]
        subj = spec.get("podSelector") or {}
        # collections -> dispute (the DisputePolicy's dispute-status read) needs BOTH halves.
        if matches(subj, lab("collections")):
            for rule in spec.get("egress") or []:
                for peer in rule.get("to") or []:
                    if "podSelector" in peer and "namespaceSelector" not in peer and matches(peer["podSelector"], lab("dispute")):
                        egress_edge = True
        if matches(subj, lab("dispute")):
            for rule in spec.get("ingress") or []:
                for peer in rule.get("from") or []:
                    if "podSelector" in peer and "namespaceSelector" not in peer and matches(peer["podSelector"], lab("collections")):
                        ingress_edge = True
        # The reverse direction must never open: dispute does not call collections.
        if matches(subj, lab("dispute")):
            for rule in spec.get("egress") or []:
                for peer in rule.get("to") or []:
                    if "podSelector" in peer and "namespaceSelector" not in peer and matches(peer["podSelector"], lab("collections")):
                        fail(f"{where} NetworkPolicy {n}", "allows egress dispute -> collections")
    if not egress_edge:
        fail(where, "no NetworkPolicy egress collections -> dispute (the DisputePolicy needs it)")
    if not ingress_edge:
        fail(where, "no NetworkPolicy ingress dispute <- collections (the DisputePolicy needs it)")


def check_built(path):
    objs = docs(path)
    where = os.path.basename(os.path.dirname(path)) or path
    where = path
    n_containers = 0
    for o in objs:
        spec, kind = pod_spec(o)
        if spec is None:
            continue
        name = o["metadata"]["name"]
        w = f"{where} {kind}/{name}"
        pod_sc = spec.get("securityContext") or {}
        for c in (spec.get("containers") or []) + (spec.get("initContainers") or []):
            n_containers += 1
            check_container(w, c, pod_sc, long_running=(kind != "Job"))
        if spec.get("hostNetwork") or spec.get("hostPID") or spec.get("hostIPC"):
            fail(w, "uses a host namespace")
        if kind == "Deployment":
            ru = (o["spec"].get("strategy") or {}).get("rollingUpdate") or {}
            if str(ru.get("maxUnavailable")) != "0":
                fail(w, "rolling update maxUnavailable is not 0")
    for o in objs:
        if o.get("kind") == "Secret" and (o.get("data") or o.get("stringData")):
            fail(where, f"Secret {o['metadata']['name']} carries data in built output")
    check_netpol(where, objs)
    return n_containers


def check_sources(root):
    n = 0
    for dirpath, _, files in os.walk(root):
        # examples/ holds the clearly-labelled test-only secrets.example.yaml; it is not part of any kustomization.
        if os.path.relpath(dirpath, root).split(os.sep)[0] == "examples":
            continue
        for f in files:
            if not f.endswith((".yaml", ".yml")):
                continue
            p = os.path.join(dirpath, f)
            try:
                for d in docs(p):
                    n += 1
                    if d.get("kind") == "Secret" and (d.get("data") or d.get("stringData")):
                        fail(p, "Secret object with data in base/overlays")
            except yaml.YAMLError as e:
                fail(p, f"not valid YAML: {e}")
    return n


def main():
    if len(sys.argv) < 3:
        print(__doc__)
        return 2
    src, built = sys.argv[1], sys.argv[2:]
    check_sources(src)
    total = 0
    for b in built:
        total += check_built(b)
    if FAILS:
        for f in FAILS:
            print("FAIL", f)
        print(f"check_manifests: {len(FAILS)} problem(s)")
        return 1
    print(f"check_manifests: ok ({total} containers in {len(built)} overlay(s))")
    return 0


if __name__ == "__main__":
    sys.exit(main())
