import { Errored } from "solid-js";
import type { JSX } from "@solidjs/web";
import { Alert, Button, RefreshCwIcon, Skeleton } from "../ui";

export function Loading() {
  return (
    <div role="status" class="space-y-4 py-6">
      <span class="sr-only">正在加载</span>
      <Skeleton class="h-7 w-44" />
      <Skeleton class="h-36 w-full" />
    </div>
  );
}

export function LoadError(props: { message: string; retry: () => void }) {
  return (
    <Alert
      tone="danger"
      title={props.message}
      action={
        <Button variant="quiet" size="sm" onClick={props.retry}>
          <RefreshCwIcon size={14} />
          重试
        </Button>
      }
    />
  );
}

export function PageBoundary(props: { children?: JSX.Element }) {
  return (
    <Errored
      fallback={(_err, reset) => (
        <LoadError
          message="页面出错，请重新加载"
          retry={() => {
            reset();
            window.location.reload();
          }}
        />
      )}
    >
      {props.children}
    </Errored>
  );
}
