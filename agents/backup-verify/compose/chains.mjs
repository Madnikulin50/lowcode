// Цепочки правил backup-verify (BV-13). Паттерн А5: цепочка создаёт запись
// проверки и запускает агент; агент read-only (due/callbacks).
export function buildRuleChains ({ nsID, modules, agentUrl }) {
  const ns = String(nsID)
  const checks = String(modules.checks)
  const api = (agentUrl || '').replace(/\/$/, '')

  const component = (id, type, label, fields = {}) => ({
    id,
    type,
    label,
    config: { ...fields, ...(api ? { url: api } : {}) },
  })

  const createThen = (id, name, description, type, fields, kind, createFields) => ({
    id,
    name,
    description,
    entryNode: 'record',
    namespaceID: ns,
    nodes: [
      {
        id: 'record',
        type: 'crud',
        label: 'Create check',
        config: {
          operation: 'create',
          namespaceID: ns,
          moduleID: checks,
          moduleHandle: 'checks',
          fields: { kind, status: 'running', triggered_by: 'manual', ...createFields },
        },
      },
      component('run', type, 'Agent', { ...fields, recordID: '{{createdRecordID}}' }),
    ],
    edges: [{ from: 'record', to: 'run' }],
  })

  return [
    createThen(
      'bv-check-run',
      'BV: контент-проверка',
      'Создаёт checks-запись и вызывает bv/check (АВ + шифровальщики + форматы).',
      'bv/check',
      {
        connector: '{{connector}}', objectID: '{{objectID}}', snapshotID: '{{snapshotID}}',
        scenarioID: '{{scenarioID}}', profile: '{{profile}}', accessMode: '{{accessMode}}',
      },
      'content',
      { object: '{{objectID}}' },
    ),
    createThen(
      'bv-drill-run',
      'BV: киберучение',
      'Создаёт checks-запись (kind=drill) и вызывает bv/drill (песочница, RTO).',
      'bv/drill',
      {
        connector: '{{connector}}', objectID: '{{objectID}}', snapshotID: '{{snapshotID}}',
        scenarioID: '{{scenarioID}}',
      },
      'drill',
      { object: '{{objectID}}' },
    ),
    createThen(
      'bv-canary-run',
      'BV: проверка канареек',
      'Создаёт checks-запись (kind=canary) и вызывает bv/canary.',
      'bv/canary',
      { connector: '{{connector}}', objectID: '{{objectID}}', snapshotID: '{{snapshotID}}', canaries: '{{canaries}}' },
      'canary',
      { object: '{{objectID}}' },
    ),
    {
      id: 'bv-discover-run',
      name: 'BV: discovery',
      description: 'bv/discover — синхронизация объектов защиты из системы РК (items → ingest поллером).',
      entryNode: 'run',
      namespaceID: ns,
      nodes: [component('run', 'bv/discover', 'Discover', { connector: '{{connector}}', accessMode: '{{accessMode}}' })],
      edges: [],
    },
    {
      id: 'bv-due',
      name: 'BV: расписание (due)',
      description:
        'Периодически запускайте (cron/timer) с {"token":"..."}. bv/due read-only возвращает объекты, ' +
        'у которых подошёл cron; для каждого цепочка сама создаёт checks-запись и запускает проверку/учение.',
      entryNode: 'due',
      namespaceID: ns,
      nodes: [
        component('due', 'bv/due', 'List due objects'),
        { id: 'loop', type: 'foreach', label: 'For each object', config: { items: 'due', itemVar: 'object' } },
        {
          id: 'record',
          type: 'crud',
          label: 'Create check',
          config: {
            operation: 'create',
            namespaceID: ns,
            moduleID: checks,
            moduleHandle: 'checks',
            fields: {
              object: '{{object.objectID}}',
              kind: '{{object.kind}}',
              status: 'running',
              triggered_by: 'cron',
            },
          },
        },
        component('run', 'bv/check', 'Run check', {
          connector: '{{object.connector}}',
          objectID: '{{object.objectID}}',
          snapshotID: '{{object.snapshotID}}',
          scenarioID: '{{object.scenarioID}}',
          profile: '{{object.profile}}',
          accessMode: '{{object.accessMode}}',
          recordID: '{{createdRecordID}}',
        }),
      ],
      edges: [
        { from: 'due', to: 'loop' },
        { from: 'loop', to: 'record' },
        { from: 'loop', to: 'run' },
      ],
    },
  ]
}
