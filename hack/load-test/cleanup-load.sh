#!/bin/bash
#
# cleanup-load.sh - Remove all load-test workloads, pods, PVCs, PVs, and namespace
#
# Usage:
#   ./cleanup-load.sh                         # Cleanup default namespace
#   LOAD_NAMESPACE=custom ./cleanup-load.sh   # Cleanup custom namespace
#   CLEANUP_WAIT=false ./cleanup-load.sh      # Initiate cleanup without waiting
#
set -e

NAMESPACE="${LOAD_NAMESPACE:-load-test}"
WAIT="${CLEANUP_WAIT:-true}"
PV_SELECTOR="app.kubernetes.io/part-of=load-test,load-test-namespace=${NAMESPACE}"

echo "=== Cleaning up load-test workloads ==="
echo ""

if kubectl get namespace "${NAMESPACE}" &>/dev/null; then
    POD_COUNT=$(kubectl get pods -n "${NAMESPACE}" --no-headers 2>/dev/null | wc -l | tr -d ' ')
    WL_COUNT=$(kubectl get deployments,statefulsets,daemonsets,jobs,cronjobs -n "${NAMESPACE}" --no-headers 2>/dev/null | wc -l | tr -d ' ')
    PVC_COUNT=$(kubectl get pvc -n "${NAMESPACE}" --no-headers 2>/dev/null | wc -l | tr -d ' ')
    SVC_COUNT=$(kubectl get svc -n "${NAMESPACE}" --no-headers 2>/dev/null | wc -l | tr -d ' ')
    ING_COUNT=$(kubectl get ingress -n "${NAMESPACE}" --no-headers 2>/dev/null | wc -l | tr -d ' ')
    echo "-> Found ${WL_COUNT} workload controllers, ${POD_COUNT} pods, ${PVC_COUNT} PVCs, ${SVC_COUNT} services, and ${ING_COUNT} ingresses in namespace '${NAMESPACE}'"

    # 1. Delete controllers first so none recreate pods during teardown.
    echo "-> Deleting workload controllers (cronjobs, deployments, statefulsets, daemonsets, jobs)..."
    kubectl delete cronjobs,deployments,statefulsets,daemonsets,jobs -n "${NAMESPACE}" --all --ignore-not-found --wait=false

    # 2. Explicitly delete all pods (including orphaned/completed job pods) with a short
    #    grace period so volume-mounted pods release pvc-protection finalizers promptly.
    echo "-> Deleting all pods in namespace '${NAMESPACE}'..."
    if [ "${WAIT}" = "true" ]; then
        kubectl delete pods -n "${NAMESPACE}" --all --ignore-not-found --grace-period=5 --timeout=60s || \
            kubectl delete pods -n "${NAMESPACE}" --all --ignore-not-found --grace-period=0 --force 2>/dev/null || true
    else
        kubectl delete pods -n "${NAMESPACE}" --all --ignore-not-found --grace-period=5 --wait=false
    fi

    # 3. Delete remaining namespaced networking/storage resources.
    kubectl delete pvc,svc,ingress -n "${NAMESPACE}" --all --ignore-not-found --wait=false

    # 4. Delete the namespace itself.
    echo "-> Deleting namespace '${NAMESPACE}'..."
    if [ "${WAIT}" = "true" ]; then
        kubectl delete namespace "${NAMESPACE}" --ignore-not-found --timeout=90s
    else
        kubectl delete namespace "${NAMESPACE}" --ignore-not-found --wait=false
    fi
else
    echo "ℹ Namespace '${NAMESPACE}' does not exist."
fi

# 5. Clean up cluster-scoped PersistentVolumes (labeled static PVs and any retained PVs
#    still referencing the deleted namespace).
PV_COUNT=$(kubectl get pv -l "${PV_SELECTOR}" --no-headers 2>/dev/null | wc -l | tr -d ' ')
if [ "${PV_COUNT}" -gt 0 ]; then
    echo "-> Deleting ${PV_COUNT} labeled PersistentVolume(s)..."
    kubectl delete pv -l "${PV_SELECTOR}" --ignore-not-found --wait=false
fi

ORPHAN_PVS=$(kubectl get pv -o jsonpath="{range .items[?(@.spec.claimRef.namespace=='${NAMESPACE}')]}{.metadata.name}{'\n'}{end}" 2>/dev/null || true)
if [ -n "${ORPHAN_PVS}" ]; then
    echo "-> Deleting retained PersistentVolume(s) bound to namespace '${NAMESPACE}'..."
    echo "${ORPHAN_PVS}" | xargs -r kubectl delete pv --ignore-not-found --wait=false
fi

echo ""
if [ "${WAIT}" = "true" ]; then
    echo "✓ Cleanup complete. All workloads, pods, PVCs, PVs, and namespace '${NAMESPACE}' removed."
else
    echo "✓ Cleanup initiated. Namespace deletion in progress."
    echo "Check status: kubectl get all,pvc,ingress -n ${NAMESPACE}"
fi
