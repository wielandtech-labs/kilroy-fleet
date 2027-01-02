// SPDX-License-Identifier: Apache-2.0
import { useRouter } from 'expo-router'
import { useRef, useState } from 'react'
import { Image, Pressable, StyleSheet, Text, View } from 'react-native'
import type { AnswerResult, NoPhotoReason, TemplateComponent, TemplateZone } from '../../api/client.gen'
import { useFleet } from '../fleet/context'
import { deletePhotoFile, photoFile, type SavedPhoto } from '../photos/photos'
import { text } from '../text'
import {
  alreadyReported,
  removePhoto,
  saveAnswer,
  stillThere,
  type Answer,
  type AnswerChange,
  type Inspection,
} from '../walkaround/walkaround'
import { themed, touchHeight } from './theme'
import { localTime } from './time'
import { Button, Field, Notice, Paragraph, Problem } from './ui'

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
  const write = (change: () => AnswerChange) =>
    fleet
      .write((database) => saveAnswer(database, inspection, zone, component, change()))
      .then(() => setFailed(false), () => setFailed(true))
  const save = (change: AnswerChange) => void write(() => change)
  // The note that waits to be saved. What is typed meanwhile goes into it: with a save for every
  // letter, a slow phone would fall behind, and lose the end of the note if the app stopped.
  const waiting = useRef<{ note: string } | null>(null)
  const saveNote = (note: string) => {
    if (waiting.current !== null) {
      waiting.current.note = note
      return
    }
    const next = { note }
    waiting.current = next
    const stopWaiting = () => {
      if (waiting.current === next) waiting.current = null
    }
    // A save that fails may never have started.
    void write(() => {
      stopWaiting()
      return next
    }).then(stopWaiting)
  }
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
              defect={result === 'defect'}
              label={`${name}: ${text(`answer.${result}`)}`}
              shown={text(`answer.${result}`)}
              chosen={answer?.result === result}
              onPress={() => save({ result })}
            />
          ))}
      </View>
      {failed && <Problem>{text('answer.not_saved')}</Problem>}
      {alreadyReported(inspection, component, answer).map((known) => (
        <View key={known.id} style={styles.known}>
          <Paragraph>
            {'reported_at' in known
              ? text('answer.reported', { time: localTime(known.reported_at), note: known.note })
              : text('answer.reported_here', { note: known.note })}
          </Paragraph>
          <Choice
            label={text('answer.still_there_for', { component: name, note: known.note })}
            shown={text('answer.still_there')}
            defect
            chosen={answer?.result === 'defect' && answer.existingDefectId === known.id}
            onPress={() => save({ stillThere: known.id, note: text('answer.still_there_note') })}
          />
        </View>
      ))}
      {answer?.result === 'defect' && (
        <Defect
          // Its note can change with this.
          key={answer.existingDefectId}
          inspection={inspection}
          component={component}
          answer={answer}
          save={save}
          saveNote={saveNote}
        />
      )}
    </View>
  )
}

interface ChoiceProps {
  defect: boolean
  label: string
  /** What is on the button. Its place on the screen says what it is about. */
  shown: string
  chosen: boolean
  onPress: () => void
}

function Choice({ defect, label, shown, chosen, onPress }: ChoiceProps) {
  const styles = useStyles()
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
        {shown}
      </Text>
    </Pressable>
  )
}

interface DefectProps {
  inspection: Inspection
  component: TemplateComponent
  answer: Answer
  save: (change: AnswerChange) => void
  saveNote: (note: string) => void
}

function Defect({ inspection, component, answer, save, saveNote }: DefectProps) {
  const router = useRouter()
  // What is typed shows at once. The database follows.
  const [note, setNote] = useState(answer.note)
  const { name } = component
  const isAnother = () => {
    if (note === text('answer.still_there_note')) saveNote('')
    save({ stillThere: null })
  }
  return (
    <>
      {answer.existingDefectId !== null && (
        <>
          {stillThere(inspection, answer) === undefined && <Notice>{text('answer.not_open')}</Notice>}
          <Button label={text('answer.another_problem', { component: name })} onPress={isAnother} secondary />
        </>
      )}
      <Field
        label={text('answer.note_for', { component: name })}
        value={note}
        onChangeText={(value) => {
          setNote(value)
          saveNote(value)
        }}
        multiline
        maxLength={2000}
      />
      {note.trim() === '' && <Paragraph>{text('answer.note_needed')}</Paragraph>}
      <Photos photos={answer.photos} describe={(number) => text('answer.photo_number', { number, component: name })} />
      <Button
        label={text('answer.photo_for', { component: name })}
        onPress={() =>
          router.push({ pathname: '/photo', params: { inspection: inspection.id, component: component.id } })
        }
        secondary
      />
      {component.defect_needs_photo && answer.photos.length === 0 && <NoPhoto name={name} reason={answer.noPhotoReason} save={save} />}
    </>
  )
}

const noPhotoReasons: NoPhotoReason[] = ['camera_broken', 'camera_blocked', 'other']

interface NoPhotoProps {
  /** Of the component. */
  name: string
  reason: NoPhotoReason | null
  save: (change: AnswerChange) => void
}

/** Lets a driver whose camera does not work give a reason instead of a photo that is needed. */
function NoPhoto({ name, reason, save }: NoPhotoProps) {
  const styles = useStyles()
  const [asked, setAsked] = useState(false)
  const question = text('answer.no_photo_why')
  return (
    <>
      {reason === null && <Paragraph>{text('answer.photo_needed')}</Paragraph>}
      {reason === null && !asked ? (
        <Button label={text('answer.no_photo_for', { component: name })} onPress={() => setAsked(true)} secondary />
      ) : (
        <>
          <Paragraph>{question}</Paragraph>
          <View accessibilityRole="radiogroup" accessibilityLabel={question} style={styles.answers}>
            {noPhotoReasons.map((one) => {
              const shown = text(`no_photo_reason.${one}`)
              return (
                <Choice
                  key={one}
                  label={text('answer.no_photo_reason', { component: name, reason: shown })}
                  shown={shown}
                  defect={false}
                  chosen={reason === one}
                  onPress={() => save({ noPhotoReason: one })}
                />
              )
            })}
          </View>
        </>
      )}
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
    known: { gap: 8, padding: 12, borderRadius: 8, backgroundColor: colors.noticeBackground },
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
