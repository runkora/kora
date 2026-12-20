'use client';

/** @tier 3 — Review the grant or role and its permissions before deleting it. */
import {
  Alert,
  Button,
  Modal,
  ModalBody,
  ModalFooter,
  ModalHeader,
  Stack,
  type ConfirmDialogProps,
} from '@runkora/hades';

export function DeleteAssignmentDialog({
  open,
  title,
  description,
  children,
  confirming,
  error,
  onConfirm,
  onClose,
}: Omit<ConfirmDialogProps, 'confirmLabel' | 'size'>) {
  return (
    <Modal open={open} onClose={onClose} size="lg">
      <ModalHeader title={title} description={description} />
      <ModalBody flushY>
        <Stack gap="comfortable" minWidth="none">
          {children}
          {error && <Alert variant="error">{error}</Alert>}
        </Stack>
      </ModalBody>
      <ModalFooter>
        <Button variant="outline" size="sm" onClick={onClose} disabled={confirming}>
          Cancel
        </Button>
        <Button variant="destructive" size="sm" onClick={onConfirm} disabled={confirming}>
          {confirming ? 'Deleting…' : title}
        </Button>
      </ModalFooter>
    </Modal>
  );
}
