import { For, omit } from "solid-js";
import type { JSX } from "@solidjs/web";
import {
  Activity,
  AlertCircle,
  AlertTriangle,
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  AudioLines,
  AudioWaveform,
  Blocks,
  ChartNoAxesCombined,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Clock,
  Code2,
  Copy,
  Cpu,
  Download,
  ExternalLink,
  Eye,
  EyeOff,
  FileAudio,
  Folder,
  GitBranch,
  Info,
  KeyRound,
  Layers,
  Loader2,
  LogOut,
  Menu,
  Mic,
  MicOff,
  Monitor,
  Moon,
  MoreHorizontal,
  Palette,
  Pause,
  Pencil,
  Play,
  Plug,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  Search,
  Send,
  Server,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Square,
  Star,
  Sun,
  Terminal,
  Timer,
  Trash2,
  Upload,
  Volume2,
  VolumeX,
  WandSparkles,
  X,
  Zap,
  type IconNode,
} from "lucide";
import { cn } from "./cn";

export interface IconProps extends JSX.SvgSVGAttributes<SVGSVGElement> {
  size?: number | string;
  strokeWidth?: number | string;
}

export function renderIconNode(node: IconNode, props: IconProps = {}): JSX.Element {
  const rest = omit(props, "size", "strokeWidth", "class");
  const size = () => props.size ?? 16;
  const strokeWidth = () => props.strokeWidth ?? 1.75;

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      width={size()}
      height={size()}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width={strokeWidth()}
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
      class={cn("shrink-0", props.class)}
      {...rest}
    >
      <For each={node}>
        {([tag, attrs]) => {
          const elProps = attrs as Record<string, any>;
          if (tag === "path") return <path {...elProps} />;
          if (tag === "circle") return <circle {...elProps} />;
          if (tag === "rect") return <rect {...elProps} />;
          if (tag === "line") return <line {...elProps} />;
          if (tag === "polyline") return <polyline {...elProps} />;
          if (tag === "polygon") return <polygon {...elProps} />;
          if (tag === "ellipse") return <ellipse {...elProps} />;
          return null;
        }}
      </For>
    </svg>
  );
}

export function createLucideIcon(node: IconNode) {
  return function LucideIcon(props: IconProps) {
    return renderIconNode(node, props);
  };
}

export type IconComponent = (props: IconProps) => JSX.Element;

export const Icon = (props: IconProps & { node: IconNode }) =>
  renderIconNode(props.node, omit(props, "node"));

export const ActivityIcon = createLucideIcon(Activity);
export const AlertCircleIcon = createLucideIcon(AlertCircle);
export const AlertTriangleIcon = createLucideIcon(AlertTriangle);
export const ArrowDownIcon = createLucideIcon(ArrowDown);
export const ArrowLeftIcon = createLucideIcon(ArrowLeft);
export const ArrowRightIcon = createLucideIcon(ArrowRight);
export const ArrowUpIcon = createLucideIcon(ArrowUp);
export const AudioLinesIcon = createLucideIcon(AudioLines);
export const AudioWaveformIcon = createLucideIcon(AudioWaveform);
export const BlocksIcon = createLucideIcon(Blocks);
export const ChartIcon = createLucideIcon(ChartNoAxesCombined);
export const CheckIcon = createLucideIcon(Check);
export const CheckCircleIcon = createLucideIcon(CheckCircle2);
export const ChevronDownIcon = createLucideIcon(ChevronDown);
export const ChevronLeftIcon = createLucideIcon(ChevronLeft);
export const ChevronRightIcon = createLucideIcon(ChevronRight);
export const ChevronUpIcon = createLucideIcon(ChevronUp);
export const ClockIcon = createLucideIcon(Clock);
export const CodeIcon = createLucideIcon(Code2);
export const CopyIcon = createLucideIcon(Copy);
export const CpuIcon = createLucideIcon(Cpu);
export const DolphinIcon: IconComponent = (props) => {
  const rest = omit(props, "size", "strokeWidth", "class");
  const size = () => props.size ?? 16;
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      width={size()}
      height={size()}
      viewBox="0 0 1000 618.86"
      fill="currentColor"
      aria-hidden="true"
      class={cn("shrink-0", props.class)}
      {...rest}
    >
      <path d="M832.78 617.18C826.33 613.22 819.02 602.12 815.98 591.69C811.73 577.05 810.3 556.51 812.47 541.09C814.27 528.23 816.49 519.92 820.93 509.43C824.36 501.29 833.36 486.41 834.84 486.41C837.6 486.41 863.65 500.48 886.3 514.2C894.87 519.39 902.02 523.77 902.18 523.93C902.77 524.51 895.11 534.96 891.56 538.42C889.52 540.39 884.76 544.19 880.97 546.84C859.74 561.71 845.2 584.61 840.2 611.05C838.59 619.61 837.79 620.26 832.78 617.18ZM8.39 598.45C4.64 597.36 1.55 594.15 0.51 590.26C-1.2 583.93 0.75 578.18 16.57 543.05C26.22 521.59 32.76 505.61 33.69 501.13C34.14 498.98 33.64 497.83 30.57 493.87C23.17 484.33 19.83 473.03 17.99 451.22C16.8 437.16 17.94 415.59 20.7 399.6C28.18 356.31 46.84 312.51 73.92 274.66C121.24 208.52 198.17 153.06 286.61 121.33C309.67 113.06 333.62 106.55 363.5 100.43L383.09 96.42L392.17 87.65C440.09 41.44 500.35 9.09 552.95 1.33C568.72 -1 601 -0.1 602.74 2.71C603.45 3.86 596.84 12.19 591.99 16.26C589.53 18.34 584.85 21.88 581.61 24.14C553.04 44.04 548.73 74.86 570.48 103.7C579.83 116.09 581.32 117.21 597.42 124.02C615.19 131.54 646.88 147.5 661.68 156.4C720.58 191.81 775.03 244.44 815.2 304.78C834.69 334.04 851.47 364.8 866.48 398.76C870.07 406.87 873.15 413.66 873.33 413.86C873.5 414.05 875.08 413.76 876.82 413.2C904.59 404.31 919.15 401.18 940 399.58C957.77 398.23 974.2 400.48 984.4 405.67C989.2 408.11 995.74 414.57 998.06 419.15C1000.64 424.23 1000.64 425.72 998.09 425.72C993.77 425.72 979.41 430.04 971.9 433.6C950.33 443.82 935.67 458.5 927.83 477.73C923.63 488.03 923.79 490.14 929.88 505.38C932.66 512.33 935.37 519.8 935.91 521.97C937.11 526.92 937.05 533.87 935.74 538.16L934.75 541.45L926.74 532.68C898.2 501.43 835.05 437.14 809.99 413.84C742.79 351.34 692.47 314.36 638.07 287.5C598.36 267.9 564.42 258.16 517.12 252.8C504.22 251.34 456.14 251.34 442.1 252.8C427.4 254.33 405.6 257.73 394.54 260.2C329.52 274.75 279.5 307.07 253.06 351.6L248.67 358.99L241.08 360.45C221.78 364.16 197.77 374.45 181.66 385.89C175.98 389.93 166.41 398.81 148.71 416.45C117.81 447.25 103.93 459 85.83 469.7C82.49 471.67 79.88 473.4 80.02 473.54C80.16 473.69 83.65 472.52 87.77 470.95C91.9 469.38 103.23 465.56 112.97 462.45C122.7 459.34 132.35 456.25 134.4 455.59C136.45 454.92 138.49 454.38 138.92 454.38C139.35 454.38 135.69 458.56 130.79 463.68C110.82 484.53 84.99 516.51 60.72 550.46C55.25 558.11 49.81 565.7 48.64 567.32C47.46 568.94 63.54 553.35 84.37 532.67C122.94 494.39 128.12 489.7 142.11 480.5C165.35 465.21 193.49 456.42 233.7 451.89C242.15 450.94 249.36 450.18 249.71 450.2C250.07 450.2 245.95 451.53 240.56 453.1C211.78 461.5 182.77 475.13 156.8 492.45C138.29 504.8 124.79 516.06 101.84 538.3C70.3 568.88 62.01 576.11 46.75 586.33C31.12 596.8 17.51 601.09 8.38 598.44L8.39 598.45ZM92.78 431.98C102.56 419.82 108.38 415.67 115.7 415.63C120.24 415.61 122.3 418.2 121.56 423L121.08 426.15L123.57 423.22C126.92 419.28 129.41 412.31 129.41 406.89C129.41 400.51 128.22 399.26 122.23 399.42C110.84 399.72 100.33 405.95 93.58 416.39C87.28 426.13 82.79 439.21 85.75 439.21C86.42 439.21 89.58 435.96 92.78 431.98ZM382.27 490.56C357.83 487.44 328.64 474.95 303.04 456.66C287.8 445.76 257.17 418.84 252.41 412.16L250.56 409.56L255.26 405.19C260.8 400.03 270.53 394.08 280.14 389.97C295.58 383.36 318.7 377.13 335.32 375.1C361.66 371.89 369.68 377.54 394.06 416.45C399.73 425.49 406.09 435.36 408.21 438.37C418.81 453.43 431.9 466.21 442.38 471.73C447.86 474.62 448.07 474.84 446.95 476.58C445.11 479.46 435.88 485.16 429.88 487.13C417.65 491.15 398 492.56 382.27 490.56ZM710.01 397.9C701.99 393.75 681.01 384.53 665.47 378.32C592.6 349.17 525.12 335.57 453.49 335.56C418.54 335.56 386.26 337.88 353.61 342.75C340.99 344.63 320.29 348.44 316.7 349.55C315.5 349.92 315.47 349.86 316.53 349.17C317.23 348.71 324.63 346.06 332.97 343.28C408.25 318.15 494.05 314.41 567.28 333.05C614.93 345.18 662.31 366.06 707.73 394.95C716.93 400.8 717.79 401.91 710.02 397.9L710.01 397.9ZM743.44 393.53C732.72 385.86 706.09 369.27 688.65 359.4C657.4 341.71 624.85 327.08 592.21 316.06C578.3 311.36 577.73 311.09 582.87 311.58C629.45 316.01 682.04 339.35 724.89 374.64C735.79 383.61 753.26 399.49 752.28 399.54C752.05 399.54 748.07 396.84 743.44 393.53Z" />
    </svg>
  );
};

export const DownloadIcon = createLucideIcon(Download);
export const ExternalLinkIcon = createLucideIcon(ExternalLink);
export const EyeIcon = createLucideIcon(Eye);
export const EyeOffIcon = createLucideIcon(EyeOff);
export const FileAudioIcon = createLucideIcon(FileAudio);
export const FolderIcon = createLucideIcon(Folder);
export const GitBranchIcon = createLucideIcon(GitBranch);
export const InfoIcon = createLucideIcon(Info);
export const KeyRoundIcon = createLucideIcon(KeyRound);
export const LayersIcon = createLucideIcon(Layers);
export const LoaderIcon = createLucideIcon(Loader2);
export const LogOutIcon = createLucideIcon(LogOut);
export const MenuIcon = createLucideIcon(Menu);
export const MicIcon = createLucideIcon(Mic);
export const MicOffIcon = createLucideIcon(MicOff);
export const MonitorIcon = createLucideIcon(Monitor);
export const MoonIcon = createLucideIcon(Moon);
export const MoreHorizontalIcon = createLucideIcon(MoreHorizontal);
export const PaletteIcon = createLucideIcon(Palette);
export const PauseIcon = createLucideIcon(Pause);
export const PencilIcon = createLucideIcon(Pencil);
export const PlayIcon = createLucideIcon(Play);
export const PlugIcon = createLucideIcon(Plug);
export const PlusIcon = createLucideIcon(Plus);
export const RadioIcon = createLucideIcon(Radio);
export const RefreshCwIcon = createLucideIcon(RefreshCw);
export const RotateCcwIcon = createLucideIcon(RotateCcw);
export const SearchIcon = createLucideIcon(Search);
export const SendIcon = createLucideIcon(Send);
export const ServerIcon = createLucideIcon(Server);
export const SettingsIcon = createLucideIcon(Settings2);
export const ShieldCheckIcon = createLucideIcon(ShieldCheck);
export const SlidersIcon = createLucideIcon(SlidersHorizontal);
export const SparklesIcon = createLucideIcon(Sparkles);
export const SquareIcon = createLucideIcon(Square);
export const StarIcon = createLucideIcon(Star);
export const SunIcon = createLucideIcon(Sun);
export const TerminalIcon = createLucideIcon(Terminal);
export const TimerIcon = createLucideIcon(Timer);
export const TrashIcon = createLucideIcon(Trash2);
export const UploadIcon = createLucideIcon(Upload);
export const Volume2Icon = createLucideIcon(Volume2);
export const VolumeXIcon = createLucideIcon(VolumeX);
export const WandIcon = createLucideIcon(WandSparkles);
export const XIcon = createLucideIcon(X);
export const ZapIcon = createLucideIcon(Zap);
