'use client';

import { useEffect, useRef } from 'react';
import cytoscape, { type Core, type ElementDefinition } from 'cytoscape';
import { Maximize, Minus, Plus } from 'lucide-react';
import { attributeLabel, displayValue, type IdentityDocument } from '@/lib/identity';
import { usePrivacy } from '@/components/privacy/Privacy';
import type { Conflict, IdentityGraph } from '@/types/graph';
import { radialLayout } from './layout';

interface GraphCanvasProps {
  graph: IdentityGraph;
  documents: IdentityDocument[];
  conflicts: Conflict[];
  selectedId?: string;
  onSelect: (id: string | undefined) => void;
  /** For a small graph: claims are dots without labels. */
  compact?: boolean;
  /** Off when the graph is only part of a page, so scrolling moves the page. */
  zoomable?: boolean;
}

const FIT_PADDING = 32;

export function GraphCanvas({ graph, documents, conflicts, selectedId, onSelect, compact = false, zoomable = true }: GraphCanvasProps) {
  const { revealed } = usePrivacy();
  const containerRef = useRef<HTMLDivElement>(null);
  const cyRef = useRef<Core | null>(null);
  const onSelectRef = useRef(onSelect);

  useEffect(() => {
    onSelectRef.current = onSelect;
  }, [onSelect]);

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    const cy = cytoscape({
      container,
      style: stylesheet(getComputedStyle(container).fontFamily),
      layout: { name: 'preset' },
      minZoom: 0.2,
      maxZoom: 2.5,
      userZoomingEnabled: zoomable,
      autoungrabify: true,
      boxSelectionEnabled: false,
    });
    cy.on('tap', (event) => onSelectRef.current(event.target === cy ? undefined : event.target.id()));
    cy.on('mouseover', 'node', () => (container.style.cursor = 'pointer'));
    cy.on('mouseout', 'node', () => (container.style.cursor = ''));
    cyRef.current = cy;

    const observer = new ResizeObserver(() => {
      cy.resize();
      cy.fit(undefined, FIT_PADDING);
    });
    observer.observe(container);
    return () => {
      observer.disconnect();
      cy.destroy();
      cyRef.current = null;
    };
  }, [zoomable]);

  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    let cancelled = false;
    // Canvas text does not re-render when a web font arrives, so wait for it.
    document.fonts.ready.then(() => {
      if (cancelled || cy.destroyed()) return;
      const before = cy.elements().boundingBox().w;
      cy.batch(() => {
        cy.elements().remove();
        cy.add(toElements(graph, documents, conflicts, compact, revealed));
      });
      if (Math.abs(cy.elements().boundingBox().w - before) > 1) cy.fit(undefined, FIT_PADDING);
      highlight(cy, selectedId);
    });
    return () => {
      cancelled = true;
    };
    // Selection has its own effect: rebuilding the graph for it would flicker.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [graph, documents, conflicts, compact, zoomable, revealed]);

  useEffect(() => {
    if (cyRef.current) highlight(cyRef.current, selectedId);
  }, [selectedId]);

  const zoom = (factor: number) => {
    const cy = cyRef.current;
    cy?.zoom({ level: cy.zoom() * factor, renderedPosition: { x: cy.width() / 2, y: cy.height() / 2 } });
  };

  return (
    <div className="absolute inset-0">
      <div
        ref={containerRef}
        role="img"
        aria-label={`Graph of ${documents.length} credentials and their claims. The dashboard lists the same facts as a table.`}
        className="size-full"
      />
      <div className="absolute bottom-4 left-4 flex rounded-lg bg-surface ring-1 ring-line-strong">
        <CanvasButton label="Zoom out" icon={Minus} onClick={() => zoom(1 / 1.25)} />
        <CanvasButton label="Zoom in" icon={Plus} onClick={() => zoom(1.25)} />
        <CanvasButton label="Fit to view" icon={Maximize} onClick={() => cyRef.current?.fit(undefined, FIT_PADDING)} />
      </div>
    </div>
  );
}

function CanvasButton({ label, icon: Icon, onClick }: { label: string; icon: typeof Plus; onClick: () => void }) {
  return (
    <button
      onClick={onClick}
      aria-label={label}
      title={label}
      className="grid size-9 place-items-center rounded-lg text-ink-2 transition-colors duration-150 hover:bg-raised hover:text-ink"
    >
      <Icon size={16} strokeWidth={1.5} />
    </button>
  );
}

function highlight(cy: Core, id: string | undefined) {
  cy.batch(() => {
    cy.elements().removeClass('selected faded');
    const node = id ? cy.getElementById(id) : undefined;
    if (!node?.length) return;
    cy.elements().not(node.closedNeighborhood()).addClass('faded');
    node.addClass('selected');
  });
}

function toElements(
  graph: IdentityGraph,
  documents: IdentityDocument[],
  conflicts: Conflict[],
  compact: boolean,
  revealed: boolean,
): ElementDefinition[] {
  const layout = radialLayout(documents, compact ? 'compact' : 'full');
  const user = graph.nodes.find((n) => n.nodeType === 'User');
  const disputed = new Set(conflicts.flatMap((c) => [c.claimAId, c.claimBId]));
  const pairs = new Set(conflicts.map((c) => [c.claimAId, c.claimBId].sort().join()));
  const ids = new Set<string>();
  const elements: ElementDefinition[] = [];

  if (user) {
    ids.add(user.nodeId);
    elements.push({ data: { id: user.nodeId, label: 'You' }, position: { x: 0, y: 0 }, classes: 'user' });
  }
  for (const doc of documents) {
    ids.add(doc.id);
    elements.push({
      data: { id: doc.id, label: compact ? doc.type : `${doc.type}${doc.expired ? ' (expired)' : ''}\n${shorten(doc.issuer, 30)}`, ink: doc.ink },
      position: layout.documents.get(doc.id),
      classes: ['document', compact && 'small', doc.expired && 'expired'].filter(Boolean).join(' '),
    });
    for (const claim of doc.claims) {
      const place = layout.claims.find((c) => c.id === claim.id);
      if (!place || ids.has(claim.id)) continue;
      ids.add(claim.id);
      elements.push({
        data: {
          id: claim.id,
          label: compact ? '' : `${attributeLabel(claim.attribute)}\n${shorten(displayValue(claim.attribute, claim.value, revealed), 28)}`,
          ink: doc.ink,
        },
        position: { x: place.x, y: place.y },
        classes: ['claim', place.side, doc.expired && 'expired', disputed.has(claim.id) && 'disputed']
          .filter(Boolean)
          .join(' '),
      });
    }
  }
  const inks = new Map(documents.map((d) => [d.id, d.ink]));
  for (const edge of graph.edges) {
    if (!ids.has(edge.sourceId) || !ids.has(edge.targetId)) continue;
    const open = edge.edgeType === 'CONTRADICTS' && pairs.has([edge.sourceId, edge.targetId].sort().join());
    if (edge.edgeType === 'CONTRADICTS' && !open) continue; // settled
    elements.push({
      data: { id: edge.edgeId, source: edge.sourceId, target: edge.targetId, ink: inks.get(edge.sourceId) ?? '#686d6a' },
      classes: open ? 'conflict' : undefined,
    });
  }
  return elements;
}

function shorten(value: string, max: number): string {
  return value.length > max ? `${value.slice(0, max - 1)}…` : value;
}

function stylesheet(fontFamily: string): cytoscape.StylesheetStyle[] {
  return [
    {
      selector: 'node',
      style: {
        'font-family': fontFamily,
        'font-size': 13,
        color: '#1a1c1b',
        label: 'data(label)',
        'text-wrap': 'wrap',
        'line-height': 1.3,
        'overlay-opacity': 0,
        'transition-property': 'opacity',
        'transition-duration': 150,
      },
    },
    {
      selector: '.user',
      style: {
        width: 64,
        height: 64,
        'background-color': '#1a1c1b',
        color: '#ffffff',
        'font-size': 15,
        'font-weight': 500,
        'text-valign': 'center',
      },
    },
    {
      selector: '.document',
      style: {
        shape: 'round-rectangle',
        width: 216,
        height: 56,
        'background-color': 'data(ink)',
        color: '#fcfbf7',
        'text-valign': 'center',
        'text-max-width': '204px',
      },
    },
    { selector: '.document.small', style: { width: 124, height: 34 } },
    {
      selector: '.claim',
      style: {
        width: 10,
        height: 10,
        'background-color': 'data(ink)',
        'text-valign': 'center',
        'text-max-width': '220px',
      },
    },
    { selector: '.claim.left', style: { 'text-halign': 'left', 'text-margin-x': -8, 'text-justification': 'right' } },
    { selector: '.claim.right', style: { 'text-halign': 'right', 'text-margin-x': 8, 'text-justification': 'left' } },
    { selector: '.document.expired', style: { 'background-color': '#777c79' } },
    { selector: '.claim.expired', style: { 'background-color': '#777c79', color: '#686d6a' } },
    { selector: '.disputed', style: { width: 14, height: 14, 'background-color': '#b3261e', color: '#b3261e', 'font-weight': 500 } },
    {
      selector: 'edge',
      style: { width: 1.25, 'line-color': 'data(ink)', 'line-opacity': 0.45, 'curve-style': 'straight', 'overlay-opacity': 0 },
    },
    {
      selector: '.conflict',
      style: {
        width: 2,
        'line-color': '#b3261e',
        'line-opacity': 1,
        'curve-style': 'unbundled-bezier',
        'control-point-distances': [60],
        'control-point-weights': [0.5],
      },
    },
    { selector: '.faded', style: { opacity: 0.2 } },
    { selector: '.selected', style: { opacity: 1, 'border-width': 3, 'border-color': '#1a1c1b', 'border-opacity': 0.35 } },
  ];
}
