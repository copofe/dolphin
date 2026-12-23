export { cn } from "./cn";

// Foundations & Icons
export * from "./icon";
export {
  ThemeProvider,
  ThemeToggle,
  useTheme,
  type ResolvedTheme,
  type ThemePreference,
} from "./theme";

// Core Primitives (Oreo + DialKit)
export {
  Button,
  ButtonGroup,
  IconButton,
  buttonVariants,
  type ButtonProps,
  type ButtonVariantProps,
  type IconButtonProps,
} from "./button";
export { Kbd, Shortcut, type KbdProps } from "./kbd";
export { Chip, ChipGroup, type ChipProps } from "./chip";
export { Tag, tagVariants, type TagPalette, type TagProps } from "./tag";
export {
  Avatar,
  AvatarGroup,
  type AgentOrbPreset,
  type AvatarPalette,
  type AvatarProps,
} from "./avatar";
export {
  AudioPulse,
  InlineProgress,
  ProgressRing,
  Skeleton,
  Spinner,
  StepLoader,
} from "./loading";
export { MediaCard, MediaGrid, type MediaCardProps } from "./media";

// DialKit Signature Tactile Controls
export { DialSlider, type DialSliderProps } from "./slider";
export { DialSwitch, Switch, type DialSwitchProps, type SwitchProps } from "./switch";
export {
  SegmentedControl,
  type SegmentedControlProps,
  type SegmentedOption,
} from "./segmented";
export { DialFolder, type DialFolderProps } from "./folder";

// Form & Input
export {
  Input,
  NumberInput,
  SearchInput,
  SecretInput,
  Select,
  Textarea,
  type InputProps,
  type NumberInputProps,
  type SearchInputProps,
  type SecretInputProps,
  type SelectProps,
  type TextareaProps,
} from "./input";
export { Checkbox, type CheckboxProps } from "./checkbox";
export { RadioGroup, type RadioGroupProps, type RadioOption } from "./radio";
export { FieldGroup, FormField, InlineLabel, type FormFieldProps } from "./form";

// Navigation & Layout
export { Tabs, TabsContent, TabsList, TabsTrigger, type TabsProps } from "./tabs";
export {
  Breadcrumb,
  Pagination,
  type BreadcrumbItem,
  type PaginationProps,
} from "./breadcrumb";
export {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
  Separator,
  StatCard,
  type CardProps,
  type StatCardProps,
} from "./card";

// Overlay & Feedback
export { Dialog, Drawer, type DialogProps, type DrawerProps } from "./dialog";
export { ConfirmAction, type ConfirmActionProps } from "./confirm-action";
export {
  CommandPalette,
  DropdownMenu,
  Popover,
  SimpleTooltip,
  type CommandAction,
  type MenuEntry,
} from "./overlays";
export { Alert, type AlertProps, type AlertTone } from "./alert";
export { Toaster, toast, type ToastItem, type ToastTone } from "./toast";

// Data Display
export { DataTable, type DataTableColumn, type DataTableProps } from "./data-table";
export { DescriptionList, type DescriptionItem } from "./description-list";
export { Meter, type MeterProps } from "./meter";
export { Timeline, type TimelineEntry } from "./timeline";
export { EmptyState, type EmptyStateProps } from "./empty";
export { CodeBlock, CopyButton } from "./code";
