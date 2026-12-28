// SPDX-License-Identifier: Apache-2.0
import { useEffect, useState, type ReactNode } from 'react'
import {
  ActivityIndicator,
  Keyboard,
  Platform,
  Pressable,
  RefreshControl,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  View,
  type TextInputProps,
} from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { text } from '../text'
import { themed, useColors, touchHeight } from './theme'

/**
 * Android draws the keyboard over the app. iOS makes room for it with a setting of the page.
 * The height leaves out the navigation bar below the keyboard.
 */
function useCoveredHeight(): number {
  const [height, setHeight] = useState(0)
  useEffect(() => {
    if (Platform.OS !== 'android') return
    const shown = Keyboard.addListener('keyboardDidShow', (event) => setHeight(event.endCoordinates.height))
    const hidden = Keyboard.addListener('keyboardDidHide', () => setHeight(0))
    return () => {
      shown.remove()
      hidden.remove()
    }
  }, [])
  return height
}

interface ScreenProps {
  children: ReactNode
  onRefresh?: () => Promise<void>
  /** Fills a page without a header in the color for problems. */
  danger?: boolean
}

/** A page that scrolls when the text is large or the keyboard is open. Pulling it down runs `onRefresh`. */
export function Screen({ children, onRefresh, danger = false }: ScreenProps) {
  const insets = useSafeAreaInsets()
  const styles = useStyles()
  const keyboard = useCoveredHeight()
  return (
    <View style={[styles.screen, danger && styles.danger, { paddingBottom: keyboard === 0 ? 0 : keyboard + insets.bottom }]}>
      <ScrollView
        contentContainerStyle={[
          styles.content,
          danger && { paddingTop: 24 + insets.top },
          { paddingBottom: 24 + insets.bottom, paddingLeft: 20 + insets.left, paddingRight: 20 + insets.right },
        ]}
        keyboardShouldPersistTaps="handled"
        automaticallyAdjustKeyboardInsets
        refreshControl={onRefresh && <PullToRefresh onRefresh={onRefresh} />}
      >
        {children}
      </ScrollView>
    </View>
  )
}

/** Android passes the page itself in `props`, and draws it inside the control. */
function PullToRefresh({ onRefresh, ...props }: { onRefresh: () => Promise<void> }) {
  const [refreshing, setRefreshing] = useState(false)
  const colors = useColors()
  const refresh = () => {
    setRefreshing(true)
    void onRefresh().finally(() => setRefreshing(false))
  }
  return (
    <RefreshControl
      {...props}
      refreshing={refreshing}
      onRefresh={refresh}
      colors={[colors.action]}
      progressBackgroundColor={colors.background}
      tintColor={colors.action}
    />
  )
}

export function Paragraph({ children, quiet = false }: { children: ReactNode; quiet?: boolean }) {
  const styles = useStyles()
  return <Text style={[styles.text, quiet && styles.quiet]}>{children}</Text>
}

export function Heading({ children }: { children: ReactNode }) {
  const styles = useStyles()
  return (
    <Text accessibilityRole="header" style={styles.heading}>
      {children}
    </Text>
  )
}

/** Something that went wrong. Screen readers announce it as soon as it appears. */
export function Problem({ children }: { children: ReactNode }) {
  const styles = useStyles()
  return (
    <Text accessibilityRole="alert" accessibilityLiveRegion="assertive" style={[styles.box, styles.problem]}>
      {children}
    </Text>
  )
}

export function Notice({ children }: { children: ReactNode }) {
  const styles = useStyles()
  return <Text style={[styles.box, styles.notice]}>{children}</Text>
}

/** Something that worked, large enough to see at arm's length. */
export function Success({ children }: { children: ReactNode }) {
  const styles = useStyles()
  return (
    <Text accessibilityLiveRegion="polite" style={[styles.box, styles.success]}>
      {children}
    </Text>
  )
}

interface ButtonProps {
  label: string
  onPress: () => void
  secondary?: boolean
  busy?: boolean
  disabled?: boolean
}

export function Button({ label, onPress, secondary = false, busy = false, disabled = busy }: ButtonProps) {
  const styles = useStyles()
  const colors = useColors()
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={label}
      accessibilityState={{ busy, disabled }}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [styles.button, secondary && styles.secondary, (pressed || disabled) && styles.pressed]}
    >
      {busy && <ActivityIndicator color={secondary ? colors.action : colors.onAction} />}
      <Text style={[styles.buttonText, secondary && styles.secondaryText]}>{label}</Text>
    </Pressable>
  )
}

export function Field({ label, hint, ...input }: { label: string; hint?: string } & TextInputProps) {
  const styles = useStyles()
  return (
    <View style={styles.field}>
      <Text style={styles.label}>{label}</Text>
      {hint !== undefined && <Text style={[styles.text, styles.quiet]}>{hint}</Text>}
      <TextInput accessibilityLabel={label} accessibilityHint={hint} style={styles.input} {...input} />
    </View>
  )
}

export function Loading() {
  const styles = useStyles()
  const colors = useColors()
  return (
    <View style={styles.loading}>
      <ActivityIndicator size="large" color={colors.action} accessibilityLabel={text('loading')} />
    </View>
  )
}

const useStyles = themed((colors) =>
  StyleSheet.create({
    screen: { flex: 1, backgroundColor: colors.background },
    danger: { backgroundColor: colors.danger },
    content: { paddingTop: 24, gap: 20, width: '100%', maxWidth: 640, alignSelf: 'center' },
    text: { fontSize: 18, lineHeight: 26, color: colors.text },
    quiet: { color: colors.quiet },
    heading: { fontSize: 26, lineHeight: 34, fontWeight: '700', color: colors.text },
    box: { fontSize: 18, lineHeight: 26, padding: 16, borderRadius: 8, overflow: 'hidden' },
    problem: { color: colors.problem, backgroundColor: colors.problemBackground },
    notice: { color: colors.text, backgroundColor: colors.noticeBackground },
    success: { fontSize: 24, lineHeight: 32, fontWeight: '700', color: colors.success, backgroundColor: colors.successBackground },
    button: {
      minHeight: touchHeight,
      flexDirection: 'row',
      alignItems: 'center',
      justifyContent: 'center',
      gap: 12,
      paddingHorizontal: 20,
      paddingVertical: 12,
      borderRadius: 8,
      borderWidth: 2,
      borderColor: colors.action,
      backgroundColor: colors.action,
    },
    secondary: { backgroundColor: colors.background },
    pressed: { opacity: 0.7 },
    buttonText: { fontSize: 18, fontWeight: '600', color: colors.onAction, textAlign: 'center', flexShrink: 1 },
    secondaryText: { color: colors.action },
    field: { gap: 6 },
    label: { fontSize: 18, fontWeight: '600', color: colors.text },
    input: {
      minHeight: touchHeight,
      fontSize: 18,
      color: colors.text,
      paddingHorizontal: 14,
      paddingVertical: 12,
      borderRadius: 8,
      borderWidth: 1,
      borderColor: colors.border,
    },
    loading: { flex: 1, alignItems: 'center', justifyContent: 'center', backgroundColor: colors.background },
  }),
)
