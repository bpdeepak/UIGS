'use client';

import { useEffect, useState } from 'react';
import clsx from 'clsx';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import type { Fact, IdentityDocument } from '@/lib/identity';
import type { Conflict, IdentityGraph } from '@/types/graph';
import { GraphCanvas } from './GraphCanvas';
import { NodeDetails } from './NodeDetails';

interface GraphViewProps {
  graph: IdentityGraph;
  documents: IdentityDocument[];
  conflicts: Conflict[];
  facts: Fact[];
  compact?: boolean;
  className?: string;
}

/** The graph with a details panel beside it, or below it where the graph is narrow. */
export function GraphView({ graph, documents, conflicts, facts, compact, className }: GraphViewProps) {
  const [selectedId, setSelectedId] = useState<string>();
  const narrow = useMediaQuery('(max-width: 767px)');
  const selected = graph.nodes.find((n) => n.nodeId === selectedId);

  // Escape closes the details panel, so the keyboard can dismiss it without
  // hunting for the close button.
  useEffect(() => {
    if (!selectedId) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setSelectedId(undefined);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [selectedId]);

  return (
    <div className={clsx('flex flex-col', !compact && 'md:flex-row', className)}>
      <div className="relative min-h-96 min-w-0 flex-1">
        <GraphCanvas
          graph={graph}
          documents={documents}
          conflicts={conflicts}
          selectedId={selectedId}
          onSelect={setSelectedId}
          compact={compact || narrow}
          zoomable={!compact}
        />
      </div>
      {selected && (
        <div className={clsx('flex shrink-0 flex-col p-4', !compact && 'md:w-88 md:pl-0')}>
          <NodeDetails
            key={selected.nodeId}
            node={selected}
            documents={documents}
            facts={facts}
            onClose={() => setSelectedId(undefined)}
          />
        </div>
      )}
    </div>
  );
}
