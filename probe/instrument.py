# Temporary, for issue #108: logs what the app does with the saved place.
import re, sys
def sub(path, old, new):
    s = open(path).read(); assert s.count(old) == 1, (path, old, s.count(old)); open(path, "w").write(s.replace(old, new))
P = "mobile/src/walkaround/place.tsx"
sub(P, "interface NavigationState {", "const names = (s: any) => s?.routes?.map((r: any) => r.name).join('>')\ninterface NavigationState {")
sub(P, "    const { user, opening } = restored.current\n", "    const { user, opening } = restored.current\n    console.log(`K108 state ${names(state)} opening=${opening.join('>')}`)\n")
sub(P, "name === opening[index])) return\n", "name === opening[index])) return console.log('K108 NOT SAVED, still opening')\n")
sub(P, "      if (!wanted) return\n", "      console.log(`K108 loaded [${screens.map((s) => s.name).join('>')}] wanted=${wanted}`)\n      if (!wanted) return\n")
sub(P, "      wanted = false\n", "      console.log('K108 home effect ends')\n      wanted = false\n")
N = "mobile/node_modules/expo-router/build/react-navigation/native-stack/views/NativeStackView.native.js"
sub(N, "                    onDismissed: (event)=>{\n", "                    onDismissed: (event)=>{\n                        console.log('K108 native dismissed ' + route.name + ' ' + event.nativeEvent.dismissCount);\n")
