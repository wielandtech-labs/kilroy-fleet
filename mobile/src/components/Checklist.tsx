// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { useState } from 'react'
import { Image, Pressable, StyleSheet, Text, View } from 'react-native'
import type { AnswerResult, TemplateComponent, TemplateZone } from '../../api/client.gen'
import { useFleet } from '../fleet/context'
import { photoFile, type SavedPhoto } from '../photos/photos'
import { text } from '../text'
import { deletePhotoFile } from '../walkaround/context'
import { removePhoto, saveAnswer, type Answer, type Inspection } from '../walkaround/walkaround'
import { themed, touchHeight } from './theme'
import { Button, Field, Paragraph, Problem } from './ui'

const order: AnswerResult[] = ['ok', 'defect', 'not_applicable']

/** The components of a zone. Every change is saved at once, so there is no button to save. */
export function Checklist({ inspection, zone }: { inspection: Inspection; zone: TemplateZone }) {
  return zone.components.map((component) => (
    <Component key={component.id} inspection={inspection} zone={zone} component={component} answer={inspection.answers.get(component.id)} />
  ))
}

interface ComponentProps {
  inspection: Inspection
  zone: TemplateZone
  component: TemplateComponent
  answer: Answer | undefined
}

function Component({ inspection, zone, component, answer }: ComponentProps) {
  const styles = useStyles()
  const { fleet } = useFleet()
  const [failed, setFailed] = useState(false)
  const save = (change: Parameters<typeof saveAnswer>[4]) =>
    void fleet
      .write((database) => saveAnswer(database, inspection, zone, component, change))
      .then(() => setFailed(false), () => setFailed(true))
  const { name } = component
  return (
    <View style={styles.component}>
      <Text accessibilityRole="header" style={styles.name}>
        {name}
      </Text>
      {component.instructions !== '' && <Paragraph quiet>{component.instructions}</Paragraph>}
      <View accessibilityRole="radiogroup" accessibilityLabel={name} style={styles.answers}>
        {order
          .filter((result) => component.allowed_answers.includes(result))
          .map((result) => (
            <Choice
              key={result}
              result={result}
              label={`${name}: ${text(`answer.${result}`)}`}
              chosen={answer?.result === result}
              onPress={() => save({ result })}
            />
          ))}
      </View>
      {failed && <Problem>{text('answer.not_saved')}</Problem>}
      {answer?.result === 'defect' && (
        <Defect inspection={inspection} component={component} answer={answer} onNote={(note) => save({ note })} />
      )}
    </View>
  )
}

interface ChoiceProps {
  result: AnswerResult
  label: string
  chosen: boolean
  onPress: () => void
}

function Choice({ result, label, chosen, onPress }: ChoiceProps) {
  const styles = useStyles()
  const defect = result === 'defect'
  return (
    <Pressable
      accessibilityRole="radio"
      accessibilityLabel={label}
      accessibilityState={{ checked: chosen }}
      onPress={onPress}
      style={({ pressed }) => [
        styles.choice,
        chosen && (defect ? styles.chosenDefect : styles.chosen),
        pressed && styles.pressed,
      ]}
    >
      <Text style={[styles.choiceText, chosen && (defect ? styles.chosenDefectText : styles.chosenText)]}>
        {/* The mark says the same as the color. */}
        {chosen && '✓ '}
        {text(`answer.${result}`)}
      </Text>
    </Pressable>
  )
}

interface DefectProps {
  inspection: Inspection
  component: TemplateComponent
  answer: Answer
  onNote: (note: string) => void
}

function Defect({ inspection, component, answer, onNote }: DefectProps) {
  const router = useRouter()
  // What is typed shows at once. The database follows.
  const [note, setNote] = useState(answer.note)
  const { name } = component
  return (
    <>
      <Field
        label={text('answer.note_for', { component: name })}
        value={note}
        onChangeText={(value) => {
          setNote(value)
          onNote(value)
        }}
        multiline
        maxLength={2000}
      />
      {note.trim() === '' && <Paragraph>{text('answer.note_needed')}</Paragraph>}
      <Photos photos={answer.photos} describe={(number) => text('answer.photo_number', { number, component: name })} />
      {component.defect_needs_photo && answer.photos.length === 0 && <Paragraph>{text('answer.photo_needed')}</Paragraph>}
      <Button
        label={text('answer.photo_for', { component: name })}
        onPress={() =>
          router.push({ pathname: '/photo', params: { inspection: inspection.id, component: component.id } })
        }
        secondary
      />
    </>
  )
}

/** Shows saved photos, each with a button to remove it. */
export function Photos({ photos, describe }: { photos: SavedPhoto[]; describe: (number: string) => string }) {
  const styles = useStyles()
  const { fleet } = useFleet()
  const [failed, setFailed] = useState(false)
  const remove = (id: string) =>
    void fleet.write((database) => removePhoto(database, id)).then(() => deletePhotoFile(id)).catch(() => setFailed(true))
  return (
    <>
      {failed && <Problem>{text('something_wrong')}</Problem>}
      {photos.map(({ id }, index) => (
        <View key={id} style={styles.photo}>
          <Image accessible accessibilityLabel={describe(String(index + 1))} source={{ uri: photoFile(id).uri }} style={styles.picture} />
          <Button label={text('answer.remove_photo', { number: String(index + 1) })} onPress={() => remove(id)} secondary />
        </View>
      ))}
    </>
  )
}

const useStyles = themed((colors) =>
  StyleSheet.create({
    component: { gap: 12, paddingTop: 20, borderTopWidth: 1, borderColor: colors.border },
    name: { fontSize: 20, lineHeight: 28, fontWeight: '700', color: colors.text },
    // With large text, the answers move below each other.
    answers: { flexDirection: 'row', flexWrap: 'wrap', gap: 12 },
    choice: {
      minHeight: touchHeight,
      minWidth: 96,
      flexGrow: 1,
      alignItems: 'center',
      justifyContent: 'center',
      paddingHorizontal: 16,
      paddingVertical: 12,
      borderRadius: 8,
      borderWidth: 2,
      borderColor: colors.action,
    },
    chosen: { backgroundColor: colors.action },
    chosenDefect: { backgroundColor: colors.problem, borderColor: colors.problem },
    pressed: { opacity: 0.7 },
    choiceText: { fontSize: 18, fontWeight: '600', color: colors.action, textAlign: 'center' },
    chosenText: { color: colors.onAction },
    chosenDefectText: { color: colors.background },
    photo: { gap: 12 },
    picture: { width: '100%', aspectRatio: 4 / 3, borderRadius: 8, backgroundColor: colors.noticeBackground },
  }),
)
