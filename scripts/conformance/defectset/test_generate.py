import json
import pathlib
import tempfile
import unittest
import zlib

import generate
import pdfwrite


class GenerateTest(unittest.TestCase):
    def test_files_and_expectations_are_the_listed_ones(self):
        with tempfile.TemporaryDirectory() as out:
            rows = generate.generate(pathlib.Path(out))
        pinned = json.loads(generate.CASES_FILE.read_text(encoding='utf-8'))
        self.assertEqual([r['id'] for r in rows], [r['id'] for r in pinned])
        for row, want in zip(rows, pinned, strict=True):
            self.assertEqual(row, want)

    def test_flate_is_a_zlib_stream(self):
        for data in (b'', b'text', bytes(range(256)) * 600):
            for huffman in (True, False):
                self.assertEqual(zlib.decompress(pdfwrite.flate(data, huffman)), data)


if __name__ == '__main__':
    unittest.main()
