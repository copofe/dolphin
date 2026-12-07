import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import {
  AudioLines,
  Code2,
  Mic,
  MicOff,
  Play,
  Radio,
  Sparkles,
  Upload,
} from "lucide-react";
import {
  AlertBanner,
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  CodeBlock,
  EmptyState,
  FormField,
  Input,
  Select,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Textarea,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  playgroundWSUrl,
  type PlaygroundModel,
  type PlaygroundVoice,
} from "../../lib/api";
import { generateASRCode, generateTTSCode } from "../../lib/codegen";
import {
  ExtraParamsEditor,
  resolveEffectiveExtraSpecs,
  resolveEffectiveParamSpecs,
} from "../../components/SchemaForm";
import { WaveformPlayer } from "../../lib/audio/WaveformPlayer";
import { wrapPlayable } from "../../lib/audio/wrapPlayable";
import { useMicStream } from "../../lib/audio/useMicStream";

export function PlaygroundPage() {
  const [mode, setMode] = useState<"tts" | "asr">("tts");
  const [models, setModels] = useState<PlaygroundModel[]>([]);
  const [loading, setLoading] = useState(true);

  // TTS State
  const [ttsModelId, setTtsModelId] = useState("");
  const [voices, setVoices] = useState<PlaygroundVoice[]>([]);
  const [voiceId, setVoiceId] = useState("");
  const [ttsText, setTtsText] = useState(
    "你好，欢迎使用 Voice Gateway v3。无需繁琐配置，填入厂商密钥、勾选音色即可立即在线合成与流式调用。",
  );
  const [ttsFormat, setTtsFormat] = useState("mp3");
  const [ttsSpeed, setTtsSpeed] = useState<number>(1.0);
  const [ttsInstructions, setTtsInstructions] = useState("");
  const [ttsLanguage, setTtsLanguage] = useState("");
  const [ttsExtra, setTtsExtra] = useState<Record<string, unknown>>({});
  const [ttsTransport, setTtsTransport] = useState<"http" | "ws">("http");
  const [synthesizing, setSynthesizing] = useState(false);
  const [ttsResult, setTtsResult] = useState<{
    blob: Blob;
    format: string;
    sampleRate?: number;
    channels?: number;
    ttfaMs: number;
    provider: string;
    model: string;
    ignoredParams?: string;
  } | null>(null);

  // ASR State
  const [asrModelId, setAsrModelId] = useState("");
  const [asrFile, setAsrFile] = useState<File | null>(null);
  const [asrLang, setAsrLang] = useState("");
  const [asrPrompt, setAsrPrompt] = useState("");
  const [asrRespFmt, setAsrRespFmt] = useState("verbose_json");
  const [asrExtra, setAsrExtra] = useState<Record<string, unknown>>({});
  const [transcribing, setTranscribing] = useState(false);
  const [asrOutput, setAsrOutput] = useState("");
  const [asrMeta, setAsrMeta] = useState<{ ttfaMs: number; provider: string } | null>(null);

  // Realtime ASR WebSocket + Mic
  const mic = useMicStream();
  const wsRef = useRef<WebSocket | null>(null);
  const [livePartial, setLivePartial] = useState("");
  const [liveFinals, setLiveFinals] = useState<string[]>([]);

  // Codegen tab
  const [codeTab, setCodeTab] = useState("python");

  const ttsModels = useMemo(() => models.filter((m) => m.type === "tts"), [models]);
  const asrModels = useMemo(() => models.filter((m) => m.type === "asr"), [models]);

  const currentTTS = useMemo(
    () => ttsModels.find((m) => m.id === ttsModelId) || ttsModels[0],
    [ttsModels, ttsModelId],
  );
  const currentASR = useMemo(
    () => asrModels.find((m) => m.id === asrModelId) || asrModels[0],
    [asrModels, asrModelId],
  );
  const currentVoice = useMemo(
    () => voices.find((v) => v.id === voiceId),
    [voices, voiceId],
  );

  const loadModels = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.playgroundModels();
      setModels(res.data);
      const firstTTS = res.data.find((m) => m.type === "tts");
      const firstASR = res.data.find((m) => m.type === "asr");
      if (firstTTS) {
        setTtsModelId((prev) => prev || firstTTS.id);
      }
      if (firstASR) {
        setAsrModelId((prev) => prev || firstASR.id);
      }
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "加载可用模型失败");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadModels();
  }, [loadModels]);

  useEffect(() => {
    if (!currentTTS) return;
    setTtsFormat(currentTTS.audio?.default?.format || currentTTS.audio?.formats?.[0] || "mp3");
    setTtsExtra({});
    setTtsInstructions("");
    setTtsSpeed(1.0);
    void api
      .playgroundVoices(currentTTS.id)
      .then((res) => {
        setVoices(res.data);
        setVoiceId(res.default_voice || res.data[0]?.id || "");
      })
      .catch(() => {
        setVoices([]);
        setVoiceId(currentTTS.default_voice || "");
      });
  }, [currentTTS?.id]);

  useEffect(() => {
    return () => {
      mic.stop();
      wsRef.current?.close();
    };
  }, []);

  const effectiveTTSParams = useMemo(
    () =>
      resolveEffectiveParamSpecs(
        currentTTS?.params,
        currentVoice?.param_overrides?.params,
      ),
    [currentTTS, currentVoice],
  );
  const effectiveTTSExtra = useMemo(
    () =>
      resolveEffectiveExtraSpecs(
        currentTTS?.extra_params,
        currentVoice?.param_overrides,
      ),
    [currentTTS, currentVoice],
  );

  async function runTTS() {
    if (!currentTTS) return;
    if (!ttsText.trim()) {
      toast.error("请输入要合成的文本");
      return;
    }
    setSynthesizing(true);
    setTtsResult(null);

    if (ttsTransport === "ws") {
      try {
        const chunks: ArrayBuffer[] = [];
        let readyFmt = ttsFormat;
        let readyRate = currentTTS.audio?.default?.sample_rate || 24000;
        let readyCh = currentTTS.audio?.default?.channels || 1;
        let ttfa = 0;

        await new Promise<void>((resolve, reject) => {
          const ws = new WebSocket(playgroundWSUrl("/speech/stream"));
          ws.binaryType = "arraybuffer";
          const startAt = performance.now();
          ws.onopen = () => {
            ws.send(
              JSON.stringify({
                type: "start",
                model: currentTTS.id,
                voice: voiceId || undefined,
                input: ttsText,
                format: ttsFormat,
                sample_rate: readyRate,
                channels: readyCh,
                speed: effectiveTTSParams.speed ? ttsSpeed : undefined,
                instructions: effectiveTTSParams.instructions
                  ? ttsInstructions || undefined
                  : undefined,
                language: ttsLanguage || undefined,
                extra: Object.keys(ttsExtra).length ? ttsExtra : undefined,
              }),
            );
          };
          ws.onmessage = (e) => {
            if (e.data instanceof ArrayBuffer) {
              if (!ttfa) ttfa = Math.round(performance.now() - startAt);
              chunks.push(e.data);
              return;
            }
            const ev = JSON.parse(String(e.data));
            if (ev.type === "ready") {
              if (ev.format) readyFmt = ev.format;
              if (ev.sample_rate) readyRate = ev.sample_rate;
              if (ev.channels) readyCh = ev.channels;
            } else if (ev.type === "done") {
              if (ev.ttfa_ms) ttfa = ev.ttfa_ms;
              resolve();
            } else if (ev.type === "error") {
              reject(new Error(ev.message || ev.code || "WS 合成失败"));
            }
          };
          ws.onerror = () => reject(new Error("WebSocket 连接失败"));
          ws.onclose = () => resolve();
        });

        if (chunks.length === 0) {
          throw new Error("未收到音频流数据");
        }
        const blob = wrapPlayable(chunks, readyFmt, readyRate, readyCh);
        setTtsResult({
          blob,
          format: readyFmt === "pcm" ? "wav" : readyFmt,
          sampleRate: readyRate,
          channels: readyCh,
          ttfaMs: ttfa,
          provider: currentTTS.provider,
          model: currentTTS.id,
        });
      } catch (err) {
        toast.error(err instanceof Error ? err.message : "WS 流式合成失败");
      } finally {
        setSynthesizing(false);
      }
      return;
    }

    try {
      const payload: Record<string, unknown> = {
        model: currentTTS.id,
        input: ttsText,
        response_format: ttsFormat,
      };
      if (voiceId) payload.voice = voiceId;
      if (effectiveTTSParams.speed) payload.speed = ttsSpeed;
      if (effectiveTTSParams.instructions && ttsInstructions.trim()) {
        payload.instructions = ttsInstructions.trim();
      }
      if (ttsLanguage.trim()) payload.language = ttsLanguage.trim();
      if (Object.keys(ttsExtra).length > 0) payload.extra = ttsExtra;

      const res = await api.playgroundSpeech(payload);
      let playable = res.blob;
      if (ttsFormat === "pcm") {
        playable = wrapPlayable(
          [await res.blob.arrayBuffer()],
          "pcm",
          currentTTS.audio?.default?.sample_rate || 24000,
          currentTTS.audio?.default?.channels || 1,
        );
      }
      setTtsResult({
        blob: playable,
        format: ttsFormat === "pcm" ? "wav" : ttsFormat,
        sampleRate: currentTTS.audio?.default?.sample_rate,
        channels: currentTTS.audio?.default?.channels,
        ttfaMs: res.ttfaMs,
        provider: res.provider || currentTTS.provider,
        model: res.model || currentTTS.id,
        ignoredParams: res.ignoredParams,
      });
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "语音合成失败");
    } finally {
      setSynthesizing(false);
    }
  }

  async function runFileASR() {
    if (!currentASR) return;
    if (!asrFile) {
      toast.error("请先选择或拖入音频文件");
      return;
    }
    setTranscribing(true);
    setAsrOutput("");
    setAsrMeta(null);
    try {
      const form = new FormData();
      form.append("model", currentASR.id);
      form.append("file", asrFile);
      form.append("response_format", asrRespFmt);
      if (asrLang.trim()) form.append("language", asrLang.trim());
      if (asrPrompt.trim()) form.append("prompt", asrPrompt.trim());
      if (Object.keys(asrExtra).length > 0) {
        form.append("extra", JSON.stringify(asrExtra));
      }
      const res = await api.playgroundTranscribe(form);
      try {
        setAsrOutput(JSON.stringify(JSON.parse(res.raw), null, 2));
      } catch {
        setAsrOutput(res.raw);
      }
      setAsrMeta({ ttfaMs: res.ttfaMs, provider: res.provider });
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "语音转写失败");
    } finally {
      setTranscribing(false);
    }
  }

  async function toggleMicASR() {
    if (mic.recording) {
      mic.stop();
      if (wsRef.current?.readyState === WebSocket.OPEN) {
        wsRef.current.send(JSON.stringify({ type: "finish" }));
      }
      return;
    }
    if (!currentASR) return;
    setLivePartial("");
    setLiveFinals([]);
    const rate = currentASR.audio?.default?.sample_rate || 16000;
    const ws = new WebSocket(playgroundWSUrl("/transcriptions/stream"));
    wsRef.current = ws;

    ws.onopen = async () => {
      ws.send(
        JSON.stringify({
          type: "start",
          model: currentASR.id,
          format: "pcm",
          sample_rate: rate,
          channels: 1,
          language: asrLang.trim() || undefined,
          extra: Object.keys(asrExtra).length ? asrExtra : undefined,
        }),
      );
      try {
        await mic.start(rate, (pcmBuf) => {
          if (ws.readyState === WebSocket.OPEN) {
            ws.send(pcmBuf);
          }
        });
      } catch (err) {
        ws.close();
        toast.error(err instanceof Error ? err.message : "无法访问麦克风");
      }
    };
    ws.onmessage = (e) => {
      try {
        const ev = JSON.parse(String(e.data));
        if (ev.type === "partial") setLivePartial(ev.text || "");
        else if (ev.type === "final") {
          setLivePartial("");
          if (ev.text) setLiveFinals((prev) => [...prev, ev.text]);
        } else if (ev.type === "error") {
          toast.error(ev.message || "实时识别异常");
          mic.stop();
          ws.close();
        } else if (ev.type === "done") {
          ws.close();
        }
      } catch {}
    };
    ws.onclose = () => {
      mic.stop();
    };
  }

  const ttsCode = useMemo(
    () =>
      generateTTSCode({
        model: currentTTS?.id || "",
        voice: voiceId,
        input: ttsText,
        format: ttsFormat,
        speed: effectiveTTSParams.speed ? ttsSpeed : undefined,
        instructions: effectiveTTSParams.instructions ? ttsInstructions : undefined,
        language: ttsLanguage,
        extra: ttsExtra,
      }),
    [currentTTS, voiceId, ttsText, ttsFormat, ttsSpeed, ttsInstructions, ttsLanguage, ttsExtra, effectiveTTSParams],
  );

  const asrCode = useMemo(
    () =>
      generateASRCode({
        model: currentASR?.id || "",
        language: asrLang,
        prompt: asrPrompt,
        responseFormat: asrRespFmt,
        extra: asrExtra,
      }),
    [currentASR, asrLang, asrPrompt, asrRespFmt, asrExtra],
  );

  if (!loading && models.length === 0) {
    return (
      <Card>
        <CardContent className="py-14">
          <EmptyState
            icon={<Sparkles className="h-6 w-6" />}
            title="还没有已启用的语音模型"
            description="前往「厂商与插件」填入任意厂商密钥并开启模型，这里会立即就绪，无需先创建 API Key。"
            action={
              <Link to="/providers">
                <Button variant="primary">前往配置厂商与模型</Button>
              </Link>
            }
          />
        </CardContent>
      </Card>
    );
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold tracking-tight text-fg">语音测试台</h1>
          <p className="text-xs text-fg-muted">
            零前置直连测试（无需外部 API Key），参数表单随所选模型与音色动态生成，右侧同步产出可直接粘贴的调用代码。
          </p>
        </div>

        <Tabs value={mode} onValueChange={(v) => setMode(v as "tts" | "asr")}>
          <TabsList>
            <TabsTrigger value="tts">
              <AudioLines className="mr-1.5 h-3.5 w-3.5" />
              TTS 语音合成 ({ttsModels.length})
            </TabsTrigger>
            <TabsTrigger value="asr">
              <Mic className="mr-1.5 h-3.5 w-3.5" />
              ASR 语音识别 ({asrModels.length})
            </TabsTrigger>
          </TabsList>
        </Tabs>
      </div>

      {mode === "tts" ? (
        ttsModels.length === 0 ? (
          <AlertBanner tone="warning">
            当前尚未启用任何 TTS 模型，请先到「厂商与插件」开启至少一个语音合成模型。
          </AlertBanner>
        ) : (
          <div className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,0.9fr)]">
            {/* Left: Interactive Synthesis Controls */}
            <div className="space-y-4">
              <Card>
                <CardHeader className="pb-3">
                  <CardTitle className="text-[15px]">合成参数</CardTitle>
                </CardHeader>
                <CardContent className="space-y-4">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <FormField label="TTS 模型">
                      <Select
                        value={currentTTS?.id || ""}
                        options={ttsModels.map((m) => ({
                          value: m.id,
                          label: `${m.display_name} (${m.id})`,
                        }))}
                        onChange={(e) => setTtsModelId(e.target.value)}
                      />
                    </FormField>

                    <FormField label="音色 (Voice)">
                      {voices.length > 0 ? (
                        <Select
                          value={voiceId}
                          options={voices.map((v) => ({
                            value: v.id,
                            label: `${v.display_name} (${v.id})${v.is_default ? " ★" : ""}`,
                          }))}
                          onChange={(e) => setVoiceId(e.target.value)}
                        />
                      ) : (
                        <Input
                          mono
                          value={voiceId}
                          placeholder="输入厂商音色 ID"
                          onChange={(e) => setVoiceId(e.target.value)}
                        />
                      )}
                    </FormField>
                  </div>

                  <FormField label="合成文本">
                    <Textarea
                      rows={4}
                      value={ttsText}
                      onChange={(e) => setTtsText(e.target.value)}
                      placeholder="输入想要合成的文字..."
                    />
                  </FormField>

                  <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                    <FormField label="音频格式">
                      <Select
                        controlSize="sm"
                        value={ttsFormat}
                        options={(currentTTS?.audio?.formats || ["mp3", "wav", "pcm"]).map(
                          (f) => ({ value: f, label: f.toUpperCase() }),
                        )}
                        onChange={(e) => setTtsFormat(e.target.value)}
                      />
                    </FormField>

                    <FormField label="调用通道">
                      <Select
                        controlSize="sm"
                        value={ttsTransport}
                        options={[
                          { value: "http", label: "HTTP 流式" },
                          { value: "ws", label: "WS v2 纯二进制" },
                        ]}
                        onChange={(e) => setTtsTransport(e.target.value as "http" | "ws")}
                      />
                    </FormField>

                    {effectiveTTSParams.speed && (
                      <FormField
                        label={`语速 (${ttsSpeed}x)`}
                        hint={`${effectiveTTSParams.speed.min ?? 0.5}~${effectiveTTSParams.speed.max ?? 2.0}`}
                      >
                        <Input
                          controlSize="sm"
                          type="number"
                          step={0.1}
                          min={effectiveTTSParams.speed.min ?? 0.25}
                          max={effectiveTTSParams.speed.max ?? 4.0}
                          value={ttsSpeed}
                          onChange={(e) => setTtsSpeed(Number(e.target.value) || 1.0)}
                        />
                      </FormField>
                    )}

                    <FormField label="语言提示（可选）">
                      <Input
                        controlSize="sm"
                        value={ttsLanguage}
                        placeholder="zh / en / auto"
                        onChange={(e) => setTtsLanguage(e.target.value)}
                      />
                    </FormField>
                  </div>

                  {effectiveTTSParams.instructions && (
                    <FormField
                      label={effectiveTTSParams.instructions.label || "风格指令 (instructions)"}
                      hint={effectiveTTSParams.instructions.description}
                    >
                      <Input
                        value={ttsInstructions}
                        placeholder={
                          effectiveTTSParams.instructions.placeholder ||
                          "例如：用温暖克制的语气慢速播报"
                        }
                        onChange={(e) => setTtsInstructions(e.target.value)}
                      />
                    </FormField>
                  )}

                  {/* Dynamic vendor extra_params + custom JSON passthrough */}
                  <div className="border-t border-border-subtle pt-3">
                    <div className="mb-2 flex items-center justify-between">
                      <span className="text-xs font-semibold text-fg">
                        厂商专属参数 (extra)
                      </span>
                      {currentVoice?.param_overrides && (
                        <Badge tone="info">已加载该音色专属参数覆盖</Badge>
                      )}
                    </div>
                    <ExtraParamsEditor
                      key={currentTTS?.id || "tts"}
                      compact
                      specs={effectiveTTSExtra}
                      value={ttsExtra}
                      onChange={setTtsExtra}
                    />
                  </div>

                  <div className="flex items-center justify-between pt-1">
                    <span className="text-xs text-fg-subtle">
                      当前字数：{Array.from(ttsText).length} 字
                    </span>
                    <Button variant="primary" loading={synthesizing} onClick={runTTS}>
                      <Play className="h-4 w-4" />
                      立即合成试听
                    </Button>
                  </div>
                </CardContent>
              </Card>

              {ttsResult && (
                <Card>
                  <CardHeader className="pb-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <CardTitle className="text-sm">合成结果</CardTitle>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge tone="success">TTFA {ttsResult.ttfaMs} ms</Badge>
                        <Badge tone="neutral">{ttsResult.model}</Badge>
                        {ttsResult.ignoredParams && (
                          <Badge tone="warning">
                            已忽略不支持参数: {ttsResult.ignoredParams}
                          </Badge>
                        )}
                      </div>
                    </div>
                  </CardHeader>
                  <CardContent>
                    <WaveformPlayer
                      blob={ttsResult.blob}
                      format={ttsResult.format}
                      sampleRate={ttsResult.sampleRate}
                      channels={ttsResult.channels}
                      downloadName={`${ttsResult.model.replace(/\//g, "-")}.${ttsResult.format}`}
                    />
                  </CardContent>
                </Card>
              )}
            </div>

            {/* Right: Live Copyable Codegen */}
            <Card className="h-fit">
              <CardHeader className="pb-3">
                <div className="flex items-center gap-2">
                  <Code2 className="h-4 w-4 text-accent" />
                  <CardTitle className="text-[15px]">实时调用代码</CardTitle>
                </div>
                <CardDescription>
                  标准 OpenAI Audio 协议超集，复制即可在业务代码中调用。
                </CardDescription>
              </CardHeader>
              <CardContent>
                <Tabs value={codeTab} onValueChange={setCodeTab}>
                  <TabsList>
                    <TabsTrigger value="python">Python SDK</TabsTrigger>
                    <TabsTrigger value="ts">TypeScript</TabsTrigger>
                    <TabsTrigger value="curl">curl</TabsTrigger>
                    <TabsTrigger value="ws">WS v2</TabsTrigger>
                  </TabsList>
                  <TabsContent value="python" className="mt-3">
                    <CodeBlock code={ttsCode.python} language="python" />
                  </TabsContent>
                  <TabsContent value="ts" className="mt-3">
                    <CodeBlock code={ttsCode.ts} language="typescript" />
                  </TabsContent>
                  <TabsContent value="curl" className="mt-3">
                    <CodeBlock code={ttsCode.curl} language="bash" />
                  </TabsContent>
                  <TabsContent value="ws" className="mt-3">
                    <CodeBlock code={ttsCode.ws} language="javascript" />
                  </TabsContent>
                </Tabs>
              </CardContent>
            </Card>
          </div>
        )
      ) : asrModels.length === 0 ? (
        <AlertBanner tone="warning">
          当前尚未启用任何 ASR 模型，请先到「厂商与插件」开启至少一个语音识别模型。
        </AlertBanner>
      ) : (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-[minmax(0,1.2fr)_minmax(0,0.9fr)]">
          <div className="space-y-4">
            <Card>
              <CardHeader className="pb-3">
                <CardTitle className="text-[15px]">文件转写与实时麦克风识别</CardTitle>
              </CardHeader>
              <CardContent className="space-y-4">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                  <FormField label="ASR 模型" className="sm:col-span-2">
                    <Select
                      value={currentASR?.id || ""}
                      options={asrModels.map((m) => ({
                        value: m.id,
                        label: `${m.display_name} (${m.id})`,
                      }))}
                      onChange={(e) => setAsrModelId(e.target.value)}
                    />
                  </FormField>
                  <FormField label="输出格式">
                    <Select
                      value={asrRespFmt}
                      options={[
                        { value: "verbose_json", label: "verbose_json (含时间戳)" },
                        { value: "json", label: "json" },
                        { value: "text", label: "纯文本 (text)" },
                        { value: "srt", label: "SRT 字幕" },
                        { value: "vtt", label: "WebVTT 字幕" },
                      ]}
                      onChange={(e) => setAsrRespFmt(e.target.value)}
                    />
                  </FormField>
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <FormField label="识别语言（可选）">
                    <Input
                      controlSize="sm"
                      value={asrLang}
                      placeholder="留空自动识别，或填 zh / en"
                      onChange={(e) => setAsrLang(e.target.value)}
                    />
                  </FormField>
                  <FormField label="热词 / 提示词（可选）">
                    <Input
                      controlSize="sm"
                      value={asrPrompt}
                      placeholder="专有名词或上下文提示"
                      onChange={(e) => setAsrPrompt(e.target.value)}
                    />
                  </FormField>
                </div>

                <ExtraParamsEditor
                  compact
                  specs={currentASR?.extra_params}
                  value={asrExtra}
                  onChange={setAsrExtra}
                />

                <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-dashed border-border bg-surface-subtle p-3.5">
                  <label className="flex cursor-pointer items-center gap-2 text-xs font-medium text-fg">
                    <Upload className="h-4 w-4 text-accent" />
                    <span>{asrFile ? `${asrFile.name} (${Math.round(asrFile.size / 1024)} KB)` : "选择音频文件 (WAV / MP3 / M4A / FLAC)"}</span>
                    <input
                      type="file"
                      accept="audio/*"
                      className="sr-only"
                      onChange={(e) => setAsrFile(e.target.files?.[0] || null)}
                    />
                  </label>
                  <div className="flex items-center gap-2">
                    <Button
                      size="sm"
                      variant="primary"
                      loading={transcribing}
                      disabled={!asrFile}
                      onClick={runFileASR}
                    >
                      开始转写
                    </Button>
                    {currentASR?.modes?.includes("realtime") && (
                      <Button
                        size="sm"
                        variant={mic.recording ? "danger-solid" : "secondary"}
                        onClick={toggleMicASR}
                      >
                        {mic.recording ? (
                          <>
                            <MicOff className="h-3.5 w-3.5" />
                            停止实时识别
                          </>
                        ) : (
                          <>
                            <Radio className="h-3.5 w-3.5" />
                            实时麦克风 (WS)
                          </>
                        )}
                      </Button>
                    )}
                  </div>
                </div>

                {(liveFinals.length > 0 || livePartial) && (
                  <div className="rounded-xl border border-accent-border bg-accent-soft/30 p-3 text-sm space-y-1">
                    <div className="text-[11px] font-medium text-accent-text">实时流式识别结果</div>
                    {liveFinals.map((line, i) => (
                      <p key={i} className="text-fg">
                        {line}
                      </p>
                    ))}
                    {livePartial && <p className="text-fg-muted italic">{livePartial}...</p>}
                  </div>
                )}

                {asrOutput && (
                  <div className="space-y-2">
                    <div className="flex items-center justify-between">
                      <span className="text-xs font-semibold text-fg">转写结果</span>
                      {asrMeta && (
                        <Badge tone="success">
                          {asrMeta.provider} · {asrMeta.ttfaMs} ms
                        </Badge>
                      )}
                    </div>
                    <CodeBlock code={asrOutput} language={asrRespFmt.includes("json") ? "json" : "text"} />
                  </div>
                )}
              </CardContent>
            </Card>
          </div>

          <Card className="h-fit">
            <CardHeader className="pb-3">
              <div className="flex items-center gap-2">
                <Code2 className="h-4 w-4 text-accent" />
                <CardTitle className="text-[15px]">ASR 调用代码</CardTitle>
              </div>
            </CardHeader>
            <CardContent className="space-y-3">
              <CodeBlock code={asrCode.python} language="python" />
              <CodeBlock code={asrCode.curl} language="bash" />
            </CardContent>
          </Card>
        </div>
      )}
    </div>
  );
}
