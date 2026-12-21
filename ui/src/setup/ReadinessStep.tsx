import { Button } from '@mustardseednetworks/ui-shared/Button';
import { ReadinessPanel } from '../readiness-panel/ReadinessPanel.js';
import type { ReadinessCapability, SetupCopy, SetupTestIds } from './adapter.js';

interface ReadinessStepProps {
  readiness: ReadinessCapability;
  onNext(): void;
  copy: SetupCopy;
  ids: SetupTestIds;
}

export function ReadinessStep({ readiness, onNext, copy, ids }: ReadinessStepProps) {
  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm text-text-secondary">{copy.readiness.intro}</p>
      <ReadinessPanel
        readiness={readiness}
        copy={{
          ...copy.readiness,
          loading: copy.loading,
          retry: copy.retry,
          rateLimited: copy.rateLimited,
        }}
        ids={{
          item: ids.readinessItem,
          approve: ids.readinessApprove,
          password: ids.readinessPassword,
          approveSubmit: ids.readinessApproveSubmit,
          recheck: ids.readinessRecheck,
          error: ids.stepError,
          retry: ids.retry,
        }}
      />
      <div>
        <Button variant="primary" onClick={onNext} data-testid={ids.readinessContinue}>
          {copy.continue}
        </Button>
      </div>
    </div>
  );
}
