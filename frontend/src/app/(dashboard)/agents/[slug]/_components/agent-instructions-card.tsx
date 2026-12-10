'use client';

/** @tier 3 · agents/[slug]-scoped. Instructions card: rendered markdown, clamped with a fade, with a Rendered | Raw toggle. */

import { Button, Card, CardContent, CardHeader, Stack, Text } from '@runkora/hades';
import { ClampedMarkdownCard } from '@runkora/components';

interface AgentInstructionsCardProps {
  prompt: string;
  /** Opens the Configure modal at the Behaviour step. */
  onEdit: () => void;
  /** Disables Edit when the caller cannot change the agent here. */
  editDisabled?: boolean;
  /** Grows to fill the column's remaining height, so its bottom lines up with the neighbouring column. */
  fill?: boolean;
}

function EditButton({
  onEdit,
  editDisabled,
}: Pick<AgentInstructionsCardProps, 'onEdit' | 'editDisabled'>) {
  return (
    <Button
      variant="ghost"
      size="sm"
      aria-label="Edit instructions"
      disabled={editDisabled}
      onClick={onEdit}
    >
      Edit
    </Button>
  );
}

export function AgentInstructionsCard({
  prompt,
  onEdit,
  editDisabled,
  fill,
}: AgentInstructionsCardProps) {
  if (!prompt) {
    return (
      <Stack asChild grow={fill}>
        <Card column>
          <CardHeader compact title="Instructions" divider />
          <CardContent padded>
            <Stack direction="horizontal" align="center" justify="between">
              <Text size="supporting" color="muted">
                No instructions set
              </Text>
              <EditButton onEdit={onEdit} editDisabled={editDisabled} />
            </Stack>
          </CardContent>
        </Card>
      </Stack>
    );
  }

  return (
    <ClampedMarkdownCard
      title="Instructions"
      description={`${prompt.trim().split(/\s+/).length} words`}
      content={prompt}
      label="instructions"
      actions={<EditButton onEdit={onEdit} editDisabled={editDisabled} />}
      fill={fill}
    />
  );
}
