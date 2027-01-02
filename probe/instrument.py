# Temporary, for issue #108: logs what the app does with the saved place.
import re, sys
def sub(path, old, new):
    s = open(path).read(); assert s.count(old) == 1, (path, old, s.count(old)); open(path, "w").write(s.replace(old, new))
P = "mobile/src/walkaround/place.tsx"
sub(P, "interface NavigationState {", "let roots = 0\nconst names = (s: any) => s?.routes?.map((r: any) => r.name).join('>')\ninterface NavigationState {")
sub(P, "  const { fleet } = useFleet()\n  return (state) => {\n    const user = restored.current",
 "  const { fleet } = useFleet()\n  const [root] = useState(() => ++roots)\n  useEffect(() => {\n    console.log(`K108 root ${root} mounted`)\n    return () => console.log(`K108 root ${root} unmounted`)\n  }, [root])\n  return (state) => {\n    const user = restored.current\n    console.log(`K108 root ${root} state ${names(state)} ${user === null ? 'ignored' : 'SAVED'}`)")
sub(P, "      if (!wanted) return\n", "      console.log(`K108 loaded [${screens.map((s) => s.name).join('>')}] wanted=${wanted}`)\n      if (!wanted) return\n")
sub(P, "      wanted = false\n", "      console.log('K108 home effect ends')\n      wanted = false\n")
N = "mobile/node_modules/expo-router/build/react-navigation/native-stack/views/NativeStackView.native.js"
sub(N, "                    onDismissed: (event)=>{\n", "                    onDismissed: (event)=>{\n                        console.log('K108 native dismissed ' + route.name + ' ' + event.nativeEvent.dismissCount);\n")
