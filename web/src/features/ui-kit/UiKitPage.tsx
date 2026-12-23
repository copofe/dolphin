import { createSignal } from "solid-js";
import {
  ActivityIcon,
  Alert,
  AudioPulse,
  Avatar,
  AvatarGroup,
  Breadcrumb,
  Button,
  ButtonGroup,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Checkbox,
  Chip,
  ChipGroup,
  CodeBlock,
  ConfirmAction,
  DataTable,
  DescriptionList,
  DialFolder,
  DialSlider,
  DialSwitch,
  Dialog,
  Drawer,
  DropdownMenu,
  EmptyState,
  FormField,
  IconButton,
  InlineProgress,
  Input,
  Kbd,
  MediaCard,
  MediaGrid,
  Meter,
  NumberInput,
  Pagination,
  PaletteIcon,
  PlayIcon,
  Popover,
  ProgressRing,
  RadioGroup,
  SearchInput,
  SecretInput,
  SegmentedControl,
  Select,
  Separator,
  Shortcut,
  SimpleTooltip,
  Skeleton,
  SparklesIcon,
  Spinner,
  StatCard,
  StepLoader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Tag,
  Textarea,
  ThemeToggle,
  Timeline,
  toast,
} from "../../ui";

interface DemoRow {
  id: string;
  model: string;
  provider: string;
  ttfa: number;
  status: "healthy" | "degraded";
}

const demoRows: DemoRow[] = [
  { id: "1", model: "kokoro/v1", provider: "openai-compat", ttfa: 118, status: "healthy" },
  { id: "2", model: "doubao/tts-2.0", provider: "volcengine", ttfa: 164, status: "healthy" },
  { id: "3", model: "gpt-4o-mini-tts", provider: "openai", ttfa: 342, status: "degraded" },
];

export default function UiKitPage() {
  const [speed, setSpeed] = createSignal(1.15);
  const [pitch, setPitch] = createSignal(2);
  const [streamOn, setStreamOn] = createSignal(true);
  const [vadOn, setVadOn] = createSignal(false);
  const [mode, setMode] = createSignal("stream");
  const [chipVal, setChipVal] = createSignal("mp3");
  const [search, setSearch] = createSignal("");
  const [secret, setSecret] = createSignal("sk-demo-dialkit-2026");
  const [count, setCount] = createSignal("4");
  const [agree, setAgree] = createSignal(true);
  const [strategy, setStrategy] = createSignal("failover");
  const [page, setPage] = createSignal(2);
  const [dialogOpen, setDialogOpen] = createSignal(false);
  const [drawerOpen, setDrawerOpen] = createSignal(false);
  const [selectedRows, setSelectedRows] = createSignal<Set<string>>(new Set(["1"]));

  return (
    <div class="space-y-6 pb-10">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <div class="flex items-center gap-2">
            <PaletteIcon size={18} class="text-[var(--dial-accent)]" />
            <h1 class="page-title">DialKit × Oreo UI 组件库</h1>
            <Tag palette="accent">Solid 2.0</Tag>
            <Tag palette="info">@ui-sdk/solid</Tag>
          </div>
            <p class="page-description">
              全量组件实时交互预览，支持 Dark / Light 双主题与物理触感微动效。
            </p>
          </div>
          <ThemeToggle variant="full" />
        </div>

        {/* 1. DialKit Tactile Controls */}
        <Card>
          <CardHeader>
            <CardTitle>DialKit 标志性触感参数控件</CardTitle>
            <CardDescription>
              Slider 拖拽/点击编辑 · Switch 触感轨道 · Segmented 滑动指示 · Folder 折叠组
            </CardDescription>
          </CardHeader>
          <CardContent class="grid grid-cols-1 gap-5 lg:grid-cols-2">
            <div class="space-y-3">
              <DialSlider
                label="语速 Speed"
                min={0.5}
                max={2}
                step={0.05}
                unit="×"
                value={speed()}
                onChange={setSpeed}
              />
              <DialSlider
                label="音高偏移 Pitch"
                min={-12}
                max={12}
                step={1}
                unit="st"
                value={pitch()}
                onChange={setPitch}
              />
              <DialSwitch
                label="流式分块输出 (HTTP Stream)"
                checked={streamOn()}
                onCheckedChange={setStreamOn}
              />
              <DialSwitch
                label="静音检测降噪 (VAD)"
                checked={vadOn()}
                onCheckedChange={setVadOn}
              />
            </div>

            <div class="space-y-3">
              <FormField label="传输模式 Segmented Control">
                <SegmentedControl
                  value={mode()}
                  onChange={setMode}
                  options={[
                    { value: "sync", label: "HTTP 同步" },
                    { value: "stream", label: "HTTP 流式" },
                    { value: "duplex", label: "WS 双向流" },
                  ]}
                />
              </FormField>

              <DialFolder title="高级声学参数 (DialFolder)" badge="3 params" defaultOpen>
                <div class="space-y-2.5">
                  <NumberInput
                    value={count()}
                    onChange={setCount}
                    min={0}
                    max={64}
                    unit="并发"
                    aria-label="并发上限"
                  />
                  <DialSwitch
                    label="保留原始时间戳"
                    description="在响应头或流式事件中携带字级 alignment"
                    checked={streamOn()}
                    onCheckedChange={setStreamOn}
                  />
                </div>
              </DialFolder>
            </div>
          </CardContent>
        </Card>

        {/* 2. Oreo Primitives */}
        <div class="grid grid-cols-1 gap-5 lg:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle>Button · Kbd · Chip · Tag</CardTitle>
            </CardHeader>
            <CardContent class="space-y-4">
              <div class="flex flex-wrap items-center gap-2">
                <Button variant="primary">
                  <PlayIcon size={14} />
                  Primary
                </Button>
                <Button variant="quiet">Quiet</Button>
                <Button variant="surface">Surface</Button>
                <Button variant="accent">Accent</Button>
                <Button variant="ghost">Ghost</Button>
                <Button variant="danger">Danger</Button>
                <Button variant="primary" loading>
                  Loading
                </Button>
              </div>

              <div class="flex flex-wrap items-center gap-3">
                <ButtonGroup>
                  <Button variant="surface" size="sm">
                    TTS
                  </Button>
                  <Button variant="surface" size="sm">
                    ASR
                  </Button>
                  <Button variant="surface" size="sm">
                    Duplex
                  </Button>
                </ButtonGroup>
                <IconButton variant="quiet" aria-label="快捷预览">
                  <SparklesIcon size={15} />
                </IconButton>
                <Shortcut keys={["⌘", "K"]} />
                <Kbd>ESC</Kbd>
              </div>

              <Separator label="Chips & Tags" />

              <ChipGroup>
                {(["mp3", "wav", "pcm", "opus"] as const).map((fmt) => (
                  <Chip selected={chipVal() === fmt} onClick={() => setChipVal(fmt)}>
                    {fmt.toUpperCase()}
                  </Chip>
                ))}
              </ChipGroup>

              <div class="flex flex-wrap items-center gap-1.5">
                <Tag palette="neutral" dot>
                  Neutral
                </Tag>
                <Tag palette="info" dot>
                  Info
                </Tag>
                <Tag palette="purple">Purple</Tag>
                <Tag palette="pink">Pink</Tag>
                <Tag palette="mint" dot>
                  Mint
                </Tag>
                <Tag palette="orange" dot>
                  Orange
                </Tag>
                <Tag palette="danger" dot>
                  Danger
                </Tag>
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Avatar · Loading · Media</CardTitle>
            </CardHeader>
            <CardContent class="space-y-4">
              <div class="flex flex-wrap items-center gap-3">
                <Avatar agent="nova" size="lg" />
                <Avatar agent="jade" size="lg" />
                <Avatar agent="bloom" size="lg" />
                <Avatar agent="flare" size="lg" />
                <Avatar initials="VG" palette="purple" size="lg" />
                <AvatarGroup
                  max={4}
                  items={[
                    { agent: "nova" },
                    { agent: "jade" },
                    { agent: "bloom" },
                    { agent: "flare" },
                    { initials: "AI", palette: "cyan" },
                  ]}
                />
              </div>

              <div class="flex flex-wrap items-center gap-5">
                <Spinner />
                <AudioPulse />
                <ProgressRing value={72} showLabel />
                <StepLoader />
              </div>

              <InlineProgress value={68} label="语音流传输进度" />
              <div class="flex gap-2">
                <Skeleton class="h-8 w-28" />
                <Skeleton class="h-8 flex-1" />
              </div>

              <MediaGrid>
                <MediaCard
                  title="Kokoro v1 样音"
                  subtitle="WAV · 24 kHz · 00:08"
                  aspect="16:9"
                  onPlay={() => toast.info("试听 Kokoro v1 样音")}
                />
                <MediaCard
                  title="双声道会议录音"
                  subtitle="MP3 · 16 kHz · 01:24"
                  aspect="16:9"
                  gradient="radial-gradient(circle at 30% 20%, #0d9488 0%, #115e59 48%, #042f2e 100%)"
                  onPlay={() => toast.info("试听双声道会议录音")}
                />
              </MediaGrid>
            </CardContent>
          </Card>
        </div>

        {/* 3. Form & Input */}
        <Card>
          <CardHeader>
            <CardTitle>Form & Input 表单控件</CardTitle>
          </CardHeader>
          <CardContent class="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <div class="space-y-3">
              <FormField label="搜索输入框">
                <SearchInput
                  value={search()}
                  onValueChange={setSearch}
                  placeholder="搜索模型或音色…"
                  shortcut="/"
                />
              </FormField>
              <FormField label="密钥输入框">
                <SecretInput value={secret()} onValueChange={setSecret} />
              </FormField>
              <div class="grid grid-cols-2 gap-3">
                <FormField label="常规输入">
                  <Input placeholder="输入实例名称" />
                </FormField>
                <FormField label="下拉选择">
                  <Select value="zh">
                    <option value="zh">中文 (zh-CN)</option>
                    <option value="en">English (en-US)</option>
                  </Select>
                </FormField>
              </div>
              <FormField label="多行文本">
                <Textarea rows={3} placeholder="输入自定义 Prompt 或 SSML 片段…" />
              </FormField>
            </div>

            <div class="space-y-4">
              <Checkbox checked={agree()} onCheckedChange={setAgree}>
                启用自动容灾切换（主供应商 429 / 5xx 时自动降级）
              </Checkbox>
              <FormField label="路由策略 RadioGroup (card)">
                <RadioGroup
                  variant="card"
                  value={strategy()}
                  onChange={setStrategy}
                  options={[
                    { value: "failover", label: "主备顺延", description: "优先主目标，异常自动降级" },
                    { value: "lowest_ttfa", label: "最低首包延迟", description: "按滑动窗口动态择优" },
                  ]}
                />
              </FormField>
            </div>
          </CardContent>
        </Card>

        {/* 4. Navigation, Overlays & Feedback */}
        <Card>
          <CardHeader>
            <CardTitle>Navigation · Overlays · Feedback</CardTitle>
          </CardHeader>
          <CardContent class="space-y-4">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <Breadcrumb
                items={[
                  { label: "控制台", href: "/admin/providers" },
                  { label: "设计系统", href: "/admin/ui-kit" },
                  { label: "组件总览" },
                ]}
              />
              <Pagination page={page()} totalPages={5} onPageChange={setPage} />
            </div>

            <Tabs defaultValue="tab1" variant="underline">
              <TabsList>
                <TabsTrigger value="tab1">概览</TabsTrigger>
                <TabsTrigger value="tab2">调用日志</TabsTrigger>
                <TabsTrigger value="tab3">配额策略</TabsTrigger>
              </TabsList>
              <TabsContent value="tab1">
                <Alert tone="info" title="DialKit 无边框表面哲学">
                  所有输入轨道采用半透明 surface 叠加层，仅在容器边框与聚焦态给出清晰边界。
                </Alert>
              </TabsContent>
              <TabsContent value="tab2">
                <Alert tone="success" title="最近 24h 可用率 99.98%">
                  所有上游语音服务均正常运行。
                </Alert>
              </TabsContent>
              <TabsContent value="tab3">
                <Alert tone="warning" title="接近并发阈值">
                  当前有 1 个账号并发占用超过 80%。
                </Alert>
              </TabsContent>
            </Tabs>

            <div class="flex flex-wrap items-center gap-2">
              <Button variant="primary" size="sm" onClick={() => setDialogOpen(true)}>
                打开 Dialog
              </Button>
              <Button variant="quiet" size="sm" onClick={() => setDrawerOpen(true)}>
                打开 Drawer
              </Button>
              <ConfirmAction
                title="确认重置配置？"
                description="此操作仅用于演示 AlertDialog 键盘焦点与 Esc 关闭。"
                danger
                triggerLabel="AlertDialog 确认"
                onConfirm={() => {
                  toast.success("已触发确认回调");
                }}
              />
              <Popover
                trigger={
                  <Button variant="surface" size="sm">
                    打开 Popover
                  </Button>
                }
              >
                <div class="space-y-1 text-xs">
                  <div class="font-semibold text-[var(--dial-text-root)]">浮层面板</div>
                  <p class="text-[var(--dial-text-secondary)]">基于 @ui-sdk/solid Popover 实现。</p>
                </div>
              </Popover>
              <DropdownMenu
                trigger={
                  <Button variant="surface" size="sm">
                    Dropdown 菜单
                  </Button>
                }
                items={[
                  {
                    id: "copy",
                    label: "复制配置",
                    shortcut: "⌘C",
                    onSelect: () => toast.info("已复制"),
                  },
                  {
                    id: "test",
                    label: "连通性测试",
                    onSelect: () => toast.success("测试通过"),
                  },
                  {
                    id: "del",
                    label: "删除实例",
                    danger: true,
                    onSelect: () => toast.error("演示删除"),
                  },
                ]}
              />
              <SimpleTooltip content="点击弹出 DialKit Toast 通知">
                <Button
                  variant="accent"
                  size="sm"
                  onClick={() => toast.success("Solid 2 + DialKit Toast 运行正常")}
                >
                  触发 Toast
                </Button>
              </SimpleTooltip>
            </div>
          </CardContent>
        </Card>

        {/* 5. Data Display */}
        <div class="grid grid-cols-1 gap-5 lg:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle>DataTable · StatCard · Meter</CardTitle>
            </CardHeader>
            <CardContent class="space-y-4">
              <div class="grid grid-cols-2 gap-3">
                <StatCard label="平均 TTFA" value="142 ms" hint="-18% vs 昨日" tone="success" />
                <StatCard label="活跃模型" value={12} hint="TTS 8 · ASR 4" tone="accent" />
              </div>

              <Meter value={74} max={100} label="今日并发峰值占用" valueLabel="74%" />

              <DataTable
                data={demoRows}
                rowKey={(r) => r.id}
                selectable
                selectedKeys={selectedRows()}
                onSelectChange={setSelectedRows}
                columns={[
                  {
                    id: "model",
                    header: "模型",
                    sortable: true,
                    sortValue: (r) => r.model,
                    cell: (r) => <span class="font-mono">{r.model}</span>,
                  },
                  {
                    id: "ttfa",
                    header: "TTFA",
                    sortable: true,
                    sortValue: (r) => r.ttfa,
                    align: "right",
                    cell: (r) => <span class="font-mono">{r.ttfa} ms</span>,
                  },
                  {
                    id: "status",
                    header: "状态",
                    cell: (r) => (
                      <Tag palette={r.status === "healthy" ? "success" : "orange"} dot size="sm">
                        {r.status}
                      </Tag>
                    ),
                  },
                ]}
              />
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>DescriptionList · Timeline · CodeBlock · EmptyState</CardTitle>
            </CardHeader>
            <CardContent class="space-y-4">
              <DescriptionList
                items={[
                  {
                    label: "Gateway Endpoint",
                    value: "http://127.0.0.1:8080/v1",
                    mono: true,
                    copyText: "http://127.0.0.1:8080/v1",
                  },
                  { label: "Frontend Stack", value: "Solid 2.0.5 + @ui-sdk/solid + Tailwind v4" },
                ]}
              />
              <Timeline
                items={[
                  {
                    id: "1",
                    title: "热重载供应商目录完成",
                    timestamp: "2 分钟前",
                    tone: "success",
                    description: "加载 14 个内置模型",
                  },
                  {
                    id: "2",
                    title: "创建 API Key: prod-app",
                    timestamp: "18 分钟前",
                    tone: "accent",
                  },
                ]}
              />
              <CodeBlock
                language="bash"
                code={`curl -X POST http://127.0.0.1:8080/v1/audio/speech \\\n  -H "Authorization: Bearer sk-dolphin-demo" \\\n  -d '{"model":"kokoro/v1","input":"Hello Solid 2"}'`}
              />
              <EmptyState
                icon={<ActivityIcon size={20} />}
                title="EmptyState 示例"
                description="用于无数据或空搜索结果时的清晰引导。"
              />
            </CardContent>
          </Card>
        </div>

        <Dialog
          open={dialogOpen()}
          onClose={() => setDialogOpen(false)}
          title="DialKit Modal Dialog"
          description="基于原生 <dialog> 元素实现，完整支持 Escape 关闭与主题表面。"
          footer={
            <>
              <Button variant="quiet" onClick={() => setDialogOpen(false)}>
                取消
              </Button>
              <Button variant="primary" onClick={() => setDialogOpen(false)}>
                确认
              </Button>
            </>
          }
        >
          <p class="text-[13px] text-[var(--dial-text-secondary)]">
            对话框内容区域共享同一套 DialKit 间距与颜色 token。
          </p>
        </Dialog>

        <Drawer
          open={drawerOpen()}
          onOpenChange={setDrawerOpen}
          side="right"
          title="右侧抽屉面板"
        >
          <p class="text-[13px] text-[var(--dial-text-secondary)]">
            基于 @ui-sdk/solid Dialog 实现的侧边抽屉，支持焦点管理与点击遮罩关闭。
          </p>
        </Drawer>
      </div>
  );
}
