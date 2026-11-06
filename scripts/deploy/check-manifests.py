"""Checks the rendered manifests against the contract with the Tester Agent and Appendix B.

Every pod template, Jobs included, must carry a role label from the allowed list and
declare memory requests and limits equal to its component class. Run it with the
rendered overlay on stdin:

    kubectl kustomize deploy/overlays/demo | python scripts/deploy/check-manifests.py
"""
import sys

import yaml

NAMESPACE = "sistem-informasi-kebencanaan-bnpb"
ALLOWED_ROLES = {"aggregator", "store", "broker", "consumer", "api", "mock", "sensor", "other"}

# Appendix B memory (requests, limits) per role. Brokers and stream processors share
# a class, so fire-processor uses role=broker with the broker values.
MEMORY = {
    "aggregator": ("256Mi", "512Mi"),
    "store": ("512Mi", "1Gi"),
    "broker": ("512Mi", "1Gi"),
    "consumer": ("128Mi", "256Mi"),
    "api": ("128Mi", "256Mi"),
    "mock": ("64Mi", "128Mi"),
    "sensor": ("128Mi", "256Mi"),
    "other": ("128Mi", "256Mi"),
}

WORKLOADS = {"Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob"}


def pod_template(document):
    spec = document["spec"]
    if document["kind"] == "CronJob":
        return spec["jobTemplate"]["spec"]["template"]
    return spec["template"]


def problems_of(document):
    name = f'{document["kind"]}/{document["metadata"]["name"]}'
    template = pod_template(document)
    role = template.get("metadata", {}).get("labels", {}).get("role")
    if role not in ALLOWED_ROLES:
        return [f"{name}: role label {role!r} is not one of {sorted(ALLOWED_ROLES)}"]
    if document["metadata"].get("namespace") != NAMESPACE:
        return [f"{name}: not in namespace {NAMESPACE}"]
    expected = MEMORY[role]
    found = []
    containers = template["spec"].get("containers", []) + template["spec"].get("initContainers", [])
    for container in containers:
        resources = container.get("resources", {})
        actual = (resources.get("requests", {}).get("memory"), resources.get("limits", {}).get("memory"))
        if actual != expected:
            found.append(f'{name}/{container["name"]}: memory {actual} but role {role} needs {expected}')
    return found


def main():
    problems = []
    checked = 0
    for document in yaml.safe_load_all(sys.stdin):
        if document and document.get("kind") in WORKLOADS:
            checked += 1
            problems.extend(problems_of(document))
    for problem in problems:
        print(problem)
    print(f"checked {checked} workloads, {len(problems)} problems")
    return 1 if problems or checked == 0 else 0


if __name__ == "__main__":
    sys.exit(main())
