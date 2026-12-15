from pathlib import Path
import sys

from PIL import Image, ImageDraw

LEFT = {
    "0": "0001101",
    "1": "0011001",
    "2": "0010011",
    "3": "0111101",
    "4": "0100011",
    "5": "0110001",
    "6": "0101111",
    "7": "0111011",
    "8": "0110111",
    "9": "0001011",
}
ODD = {
    "0": "0100111",
    "1": "0110011",
    "2": "0011011",
    "3": "0100001",
    "4": "0011101",
    "5": "0111001",
    "6": "0000101",
    "7": "0010001",
    "8": "0001001",
    "9": "0010111",
}
RIGHT = {
    "0": "1110010",
    "1": "1100110",
    "2": "1101100",
    "3": "1000010",
    "4": "1011100",
    "5": "1001110",
    "6": "1010000",
    "7": "1000100",
    "8": "1001000",
    "9": "1110100",
}
PARITY = (
    "LLLLLL",
    "LLGLGG",
    "LLGGLG",
    "LLGGGL",
    "LGLLGG",
    "LGGLLG",
    "LGGGLL",
    "LGLGLG",
    "LGLGGL",
    "LGGLGL",
)


def encode(code):
    if len(code) != 13 or not code.isdigit():
        raise ValueError("EAN-13 requires 13 digits")
    checksum = sum(int(digit) * (3 if index % 2 == 0 else 1) for index, digit in enumerate(reversed(code[:12])))
    if (10 - checksum % 10) % 10 != int(code[-1]):
        raise ValueError("invalid EAN-13 check digit")
    left = "".join(
        (LEFT if pattern == "L" else ODD)[digit]
        for digit, pattern in zip(code[1:7], PARITY[int(code[0])], strict=True)
    )
    right = "".join(RIGHT[digit] for digit in code[7:])
    return "101" + left + "01010" + right + "101"


def main():
    output = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).with_name("pan.png")
    bits = encode("7501000111206")
    image = Image.new("RGB", (640, 480), "white")
    draw = ImageDraw.Draw(image)
    module = 5
    quiet = (640 - len(bits) * module) // 2
    for index, bit in enumerate(bits):
        if bit == "1":
            x = quiet + index * module
            draw.rectangle((x, 55, x + module - 1, 425), fill="black")
    image.save(output)


if __name__ == "__main__":
    main()
