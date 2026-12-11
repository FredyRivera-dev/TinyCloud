"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Background,
  BackgroundVariant,
  MiniMap,
  Panel,
  ReactFlow,
  ReactFlowProvider,
  useEdgesState,
  useNodesState,
  useReactFlow,
  type Edge,
} from "@xyflow/react";
import dagre from "@dagrejs/dagre";
import { Expand, RefreshDouble } from "iconoir-react";
import { SchemaTableNode, schemaHandleID, schemaNodeHeight, type SchemaFlowNode } from "./SchemaTableNode";
import type { DatabaseRelationship, DatabaseTable } from "@/lib/api";
import { Button } from "@/components/ui/button";
import "@xyflow/react/dist/style.css";

const NODE_WIDTH = 280;
const nodeTypes = { schemaTable: SchemaTableNode };

function tableID(table: DatabaseTable) {
  return `${table.schema}.${table.name}`;
}

function buildGraph(tables: DatabaseTable[], relationships: DatabaseRelationship[]) {
  const graph = new dagre.graphlib.Graph();
  graph.setDefaultEdgeLabel(() => ({}));
  graph.setGraph({ rankdir: "LR", nodesep: 42, ranksep: 110, marginx: 24, marginy: 24 });

  const known = new Set(tables.map(tableID));
  for (const table of tables) {
    graph.setNode(tableID(table), { width: NODE_WIDTH, height: schemaNodeHeight(table) });
  }
  for (const relationship of relationships) {
    const source = `${relationship.source_schema}.${relationship.source_table}`;
    const target = `${relationship.target_schema}.${relationship.target_table}`;
    if (source === target || !known.has(source) || !known.has(target)) continue;
    graph.setEdge(source, target);
  }
  dagre.layout(graph);

  const foreignByTable = new Map<string, Set<string>>();
  for (const relationship of relationships) {
    const source = `${relationship.source_schema}.${relationship.source_table}`;
    if (source === `${relationship.target_schema}.${relationship.target_table}`) continue;
    const columns = foreignByTable.get(source) ?? new Set<string>();
    columns.add(relationship.source_column);
    foreignByTable.set(source, columns);
  }

  const nodes: SchemaFlowNode[] = tables.map((table) => {
    const position = graph.node(tableID(table));
    const height = schemaNodeHeight(table);
    return {
      id: tableID(table),
      type: "schemaTable",
      position: { x: position.x - NODE_WIDTH / 2, y: position.y - height / 2 },
      data: {
        table,
        foreignColumns: [...(foreignByTable.get(tableID(table)) ?? [])],
        dimmed: false,
        onOpenTable: () => undefined,
      },
      draggable: true,
    };
  });

  const edges: Edge[] = relationships
    .filter((relationship) => {
      const source = `${relationship.source_schema}.${relationship.source_table}`;
      const target = `${relationship.target_schema}.${relationship.target_table}`;
      return known.has(source) && known.has(target);
    })
    .map((relationship) => {
      const sourceTable = tables.find(
        (table) => table.schema === relationship.source_schema && table.name === relationship.source_table,
      )!;
      const targetTable = tables.find(
        (table) => table.schema === relationship.target_schema && table.name === relationship.target_table,
      )!;
      return {
        id: `${relationship.name}:${relationship.source_schema}.${relationship.source_table}.${relationship.source_column}`,
        source: `${relationship.source_schema}.${relationship.source_table}`,
        target: `${relationship.target_schema}.${relationship.target_table}`,
        sourceHandle: schemaHandleID(sourceTable, relationship.source_column, "source"),
        targetHandle: schemaHandleID(targetTable, relationship.target_column, "target"),
        type: "smoothstep",
        animated: false,
        style: { stroke: "#a1a1aa", strokeWidth: 1.25, opacity: 0.45 },
      };
    });

  return { nodes, edges };
}

type Props = {
  tables: DatabaseTable[];
  relationships: DatabaseRelationship[];
  dimmedIds: Set<string>;
  onOpenTable: (table: DatabaseTable) => void;
};

export function SchemaCanvas(props: Props) {
  return (
    <ReactFlowProvider>
      <SchemaCanvasInner {...props} />
    </ReactFlowProvider>
  );
}

function SchemaCanvasInner({ tables, relationships, dimmedIds, onOpenTable }: Props) {
  const initial = useMemo(() => buildGraph(tables, relationships), [tables, relationships]);
  const [nodes, setNodes, onNodesChange] = useNodesState<SchemaFlowNode>(initial.nodes);
  const [edges, setEdges, onEdgesChange] = useEdgesState<Edge>(initial.edges);
  const { fitView } = useReactFlow();
  const [relayouting, setRelayouting] = useState(false);

  const fit = useCallback(() => {
    window.requestAnimationFrame(() => {
      void fitView({ padding: 0.18, duration: 350 });
    });
  }, [fitView]);

  useEffect(() => {
    const graph = buildGraph(tables, relationships);
    setNodes(graph.nodes);
    setEdges(graph.edges);
    fit();
    // fit is stable and the graph is derived from tables/relationships only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tables, relationships]);

  useEffect(() => {
    setNodes((current) =>
      current.map((node) => ({
        ...node,
        data: {
          ...node.data,
          dimmed: dimmedIds.size > 0 && !dimmedIds.has(node.id),
          onOpenTable,
        },
      })),
    );
  }, [dimmedIds, onOpenTable, setNodes]);

  useEffect(() => {
    setEdges((current) =>
      current.map((edge) => {
        const dimmed =
          dimmedIds.size > 0 && (!dimmedIds.has(edge.source) || !dimmedIds.has(edge.target));
        return {
          ...edge,
          style: { ...edge.style, opacity: dimmed ? 0.06 : 0.55 },
        };
      }),
    );
  }, [dimmedIds, setEdges]);

  function relayout() {
    setRelayouting(true);
    const graph = buildGraph(tables, relationships);
    setNodes(graph.nodes.map((node) => ({ ...node, data: { ...node.data, onOpenTable } })));
    setEdges(graph.edges);
    fit();
    window.setTimeout(() => setRelayouting(false), 400);
  }

  return (
    <div className="database-flow relative min-h-0 w-full flex-1 overflow-hidden bg-black">
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        onNodesChange={onNodesChange}
        onEdgesChange={onEdgesChange}
        fitView
        fitViewOptions={{ padding: 0.18 }}
        minZoom={0.15}
        maxZoom={1.8}
        nodesConnectable={false}
        elementsSelectable
        proOptions={{ hideAttribution: false }}
      >
        <Background variant={BackgroundVariant.Dots} gap={22} size={1} color="#383838" />
        <MiniMap
          pannable
          zoomable
          nodeColor="#27272a"
          nodeStrokeColor="#3f3f46"
          nodeBorderRadius={4}
          maskColor="rgba(0,0,0,0.72)"
          className="!bg-black"
        />
        <Panel position="top-right" className="flex items-center gap-1.5">
          <Button variant="outline" size="sm" className="border-border bg-black/70 backdrop-blur" onClick={relayout} disabled={relayouting}>
            <RefreshDouble className={relayouting ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"} />
            Auto layout
          </Button>
          <Button variant="outline" size="icon-sm" className="border-border bg-black/70 backdrop-blur" onClick={fit} aria-label="Fit to view">
            <Expand className="h-3.5 w-3.5" />
          </Button>
        </Panel>
      </ReactFlow>
      {tables.length === 0 && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
          <p className="rounded-lg border border-border bg-black px-4 py-3 text-sm text-muted-foreground">
            No tables match the current filters.
          </p>
        </div>
      )}
    </div>
  );
}
