import { LoadingPlaceholder } from "../../components/Skeleton";
import { lazy, Suspense, type ComponentProps } from "react";

// The Observe tab loads Observe's code only when it is opened.
const ObjectTelemetry = lazy(() => import("../observe/ObjectTelemetry"));

export default function ObserveTab(
  props: ComponentProps<typeof ObjectTelemetry>,
) {
  return (
    <Suspense fallback={<LoadingPlaceholder label="Loading Observe…" />}>
      <ObjectTelemetry {...props} />
    </Suspense>
  );
}
