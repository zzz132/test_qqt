"""Keep pet relocation after the retail lobby declaration is mounted."""
import importlib.util
from pathlib import Path
import unittest

ROOT = Path(__file__).parent
spec = importlib.util.spec_from_file_location('feature_patch', ROOT/'patch-python23-feature-ui.py')
patch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(patch)

class LoadOrderTests(unittest.TestCase):
    def test_main_does_not_access_the_not_yet_loaded_lobby(self):
        main = patch.source_text_for(ROOT/'feature-ui/uiMain.py')
        self.assertNotIn('qqtSharedPetPanel = UI.children.selRoom.children.petPan', main)

    def test_lobby_installs_pet_callbacks_in_main_namespace(self):
        lobby = patch.source_text_for(ROOT/'feature-ui/uiSelRoom.py')
        self.assertIn("getattr(UI.OnInit, 'im_func', UI.OnInit).func_globals", lobby)
        self.assertIn(' in qqtPetMainGlobals, qqtPetMainGlobals', lobby)
        self.assertIn('qqtSharedPetPanel = UI.children.selRoom.children.petPan', lobby)
        self.assertGreater(lobby.index('qqtPetMainGlobals ='), lobby.index('qqtPetOriginalItemHover ='))

if __name__ == '__main__':
    unittest.main()
